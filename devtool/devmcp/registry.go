package devmcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"hitkeep/devtool"
)

const workspaceCatalogTTL = 60 * time.Second

type workspaceCatalogSnapshot struct {
	loadedAt   time.Time
	rootByID   map[string]string
	rootByPath map[string]string
	fallback   string

	mu   sync.Mutex
	apps map[string]*devtool.App
}

type registryCounters struct {
	hits            atomic.Uint64
	misses          atomic.Uint64
	refreshes       atomic.Uint64
	refreshFailures atomic.Uint64
}

type workspaceRegistry struct {
	fallback     string
	ttl          time.Duration
	now          func() time.Time
	refresh      sync.Mutex
	snapshot     atomic.Pointer[workspaceCatalogSnapshot]
	routingStale atomic.Bool
	counters     registryCounters
}

type registryHealth struct {
	Hits            uint64 `json:"hits"`
	Misses          uint64 `json:"misses"`
	Refreshes       uint64 `json:"refreshes"`
	RefreshFailures uint64 `json:"refresh_failures"`
	CatalogAgeMS    int64  `json:"catalog_age_ms,omitempty"`
	WorkspaceCount  int    `json:"workspace_count"`
	RoutingStale    bool   `json:"routing_stale"`
}

func newWorkspaceRegistry(fallback string) *workspaceRegistry {
	return &workspaceRegistry{fallback: fallback, ttl: workspaceCatalogTTL, now: time.Now}
}

func (registry *workspaceRegistry) resolve(ctx context.Context, selector string, load func(string) (*devtool.App, error)) (*devtool.App, bool, error) {
	now := registry.now()
	if snapshot := registry.snapshot.Load(); snapshot != nil && now.Sub(snapshot.loadedAt) < registry.ttl {
		if app, ok, err := catalogApp(snapshot, selector, load); ok {
			if err != nil {
				return nil, false, err
			}
			registry.counters.hits.Add(1)
			return app, false, nil
		}
	}
	registry.counters.misses.Add(1)
	if err := registry.refreshCatalog(ctx, load, false); err != nil {
		registry.counters.refreshFailures.Add(1)
		registry.routingStale.Store(true)
		if snapshot := registry.snapshot.Load(); snapshot != nil {
			if app, ok, appErr := catalogApp(snapshot, selector, load); ok && appErr == nil {
				return app, true, nil
			}
		}
		return nil, true, fmt.Errorf("refresh workspace catalog: %w", err)
	}
	if app, ok, err := catalogApp(registry.snapshot.Load(), selector, load); ok {
		return app, false, err
	}
	return nil, false, fmt.Errorf("workspace %q is not one of the configured fallback clone's HitKeep workspaces", selector)
}

func (registry *workspaceRegistry) resolveFresh(ctx context.Context, selector string, load func(string) (*devtool.App, error)) (*devtool.App, error) {
	registry.counters.misses.Add(1)
	if err := registry.refreshCatalog(ctx, load, true); err != nil {
		registry.counters.refreshFailures.Add(1)
		registry.routingStale.Store(true)
		return nil, fmt.Errorf("refresh workspace catalog before starting work: %w", err)
	}
	if app, ok, err := catalogApp(registry.snapshot.Load(), selector, load); ok {
		return app, err
	}
	return nil, fmt.Errorf("workspace %q is not one of the refreshed fallback clone's HitKeep workspaces", selector)
}

func (registry *workspaceRegistry) refreshCatalog(_ context.Context, load func(string) (*devtool.App, error), force bool) error {
	registry.refresh.Lock()
	defer registry.refresh.Unlock()

	if snapshot := registry.snapshot.Load(); !force && snapshot != nil && registry.now().Sub(snapshot.loadedAt) < registry.ttl {
		return nil
	}
	if registry.fallback == "" {
		return errors.New("no configured fallback HitKeep workspace is available")
	}
	fallback, err := load(registry.fallback)
	if err != nil {
		return fmt.Errorf("resolve fallback workspace: %w", err)
	}
	identities, err := devtool.ListWorkspaceIdentities(fallback.Root())
	if err != nil {
		return fmt.Errorf("list HitKeep workspaces: %w", err)
	}
	previous := registry.snapshot.Load()
	snapshot := &workspaceCatalogSnapshot{
		rootByID:   make(map[string]string, len(identities)),
		rootByPath: make(map[string]string, len(identities)),
		apps:       make(map[string]*devtool.App, len(identities)),
	}
	snapshot.apps[fallback.Root()] = fallback
	for _, workspace := range identities {
		if workspace.ID == "" {
			continue
		}
		cleanRoot, cleanErr := filepath.Abs(filepath.Clean(workspace.Root))
		if cleanErr != nil {
			continue
		}
		snapshot.rootByID[workspace.ID] = cleanRoot
		snapshot.rootByPath[cleanRoot] = cleanRoot
		if samePath(cleanRoot, fallback.Root()) {
			snapshot.fallback = cleanRoot
			snapshot.apps[cleanRoot] = fallback
		} else if previous != nil {
			previous.mu.Lock()
			if cached := previous.apps[cleanRoot]; cached != nil {
				snapshot.apps[cleanRoot] = cached
			}
			previous.mu.Unlock()
		}
	}
	if snapshot.fallback == "" {
		return errors.New("configured fallback disappeared during workspace discovery")
	}
	// Stamp freshness after discovery completes so catalog age reflects real staleness.
	snapshot.loadedAt = registry.now()
	registry.snapshot.Store(snapshot)
	registry.routingStale.Store(false)
	registry.counters.refreshes.Add(1)
	return nil
}

func catalogApp(snapshot *workspaceCatalogSnapshot, selector string, load func(string) (*devtool.App, error)) (*devtool.App, bool, error) {
	if snapshot == nil {
		return nil, false, nil
	}
	root := ""
	if selector == "" {
		root = snapshot.fallback
	} else if found := snapshot.rootByID[selector]; found != "" {
		root = found
	} else if clean, err := filepath.Abs(filepath.Clean(selector)); err == nil {
		if found := snapshot.rootByPath[clean]; found != "" {
			root = found
		} else if resolved, evalErr := filepath.EvalSymlinks(clean); evalErr == nil {
			root = snapshot.rootByPath[resolved]
		}
	}
	if root == "" {
		return nil, false, nil
	}
	snapshot.mu.Lock()
	app := snapshot.apps[root]
	snapshot.mu.Unlock()
	if app != nil {
		return app, true, nil
	}
	loaded, err := load(root)
	if err != nil {
		return nil, true, err
	}
	snapshot.mu.Lock()
	snapshot.apps[root] = loaded
	snapshot.mu.Unlock()
	return loaded, true, nil
}

func (registry *workspaceRegistry) health() registryHealth {
	health := registryHealth{
		Hits:            registry.counters.hits.Load(),
		Misses:          registry.counters.misses.Load(),
		Refreshes:       registry.counters.refreshes.Load(),
		RefreshFailures: registry.counters.refreshFailures.Load(),
	}
	if snapshot := registry.snapshot.Load(); snapshot != nil {
		health.CatalogAgeMS = registry.now().Sub(snapshot.loadedAt).Milliseconds()
		health.WorkspaceCount = len(snapshot.rootByID)
		health.RoutingStale = registry.routingStale.Load() || health.CatalogAgeMS > registry.ttl.Milliseconds()
	}
	return health
}

type contextInput struct {
	workspaceInput
	View string `json:"view,omitempty" jsonschema:"Bounded view: current, workspaces, catalog, configuration, handoff, or runtime"`
}

type runStartInput struct {
	workspaceInput
	Kind        string   `json:"kind" jsonschema:"Finite run kind: setup, qa, build, or smoke"`
	PlanID      string   `json:"plan_id,omitempty" jsonschema:"Optional source-bound QA plan identifier; omitted plans are created automatically"`
	Profile     string   `json:"profile,omitempty" jsonschema:"QA profile: changed, complete, pr, or full"`
	GateIDs     []string `json:"gate_ids,omitempty" jsonschema:"Optional explicit canonical gate identifiers"`
	Variant     string   `json:"variant,omitempty" jsonschema:"Build variant"`
	Target      string   `json:"target,omitempty" jsonschema:"Build target"`
	WaitSeconds int      `json:"wait_seconds,omitempty" jsonschema:"Optional bounded wait time in seconds (0-60) before returning"`
}

type devStatusInput struct {
	workspaceInput
	Cursor int64 `json:"cursor,omitempty" jsonschema:"Next event cursor"`
	Limit  int   `json:"limit,omitempty" jsonschema:"Maximum events, default 50 and maximum 200"`
}

type devStopInput struct {
	workspaceInput
	GenerationID string `json:"generation_id" jsonschema:"Exact observed development generation identifier"`
}

type runStatusInput struct {
	workspaceInput
	RunID  string `json:"run_id" jsonschema:"Validated hk run identifier"`
	GateID string `json:"gate_id,omitempty" jsonschema:"Optional gate identifier for bounded logs"`
	Cursor int    `json:"cursor,omitempty" jsonschema:"Next log cursor"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum log entries, default 50 and maximum 200"`
}
