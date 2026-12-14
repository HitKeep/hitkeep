package sites

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const archiveName = "sites.hitkeep.zip"
const stageName = "verified"

type migrationSite struct {
	ID       uuid.UUID `json:"id"`
	Domain   string    `json:"domain"`
	Rows     int64     `json:"rows"`
	FirstDay string    `json:"first_day,omitempty"`
	LastDay  string    `json:"last_day,omitempty"`
	Status   string    `json:"status"`
	NewID    uuid.UUID `json:"new_site_id,omitzero"`
}

type migrationJob struct {
	ID        uuid.UUID       `json:"id"`
	Direction string          `json:"direction"`
	Status    string          `json:"status"`
	Sites     []migrationSite `json:"sites"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	Size      int64           `json:"size_bytes"`
	Received  int64           `json:"received_bytes"`
}

// Keep ownership and the verified file list off the wire.
type migrationRecord struct {
	Team, Actor uuid.UUID
	Job         migrationJob
	Captures    []database.PortableSite
}
type migrations struct {
	ctx    *shared.Context
	root   string
	limit  int64
	life   context.Context
	wg     sync.WaitGroup
	mu     sync.Mutex
	jobs   map[uuid.UUID]migrationRecord
	active map[uuid.UUID]context.CancelFunc
}

func RegisterMigrations(mux *http.ServeMux, c *shared.Context) func(context.Context) error {
	if c.Config == nil || c.Store == nil || c.TenantStores == nil || c.Config.DataPath == "" {
		return nil
	}
	life, cancel := context.WithCancel(context.Background())
	m := newMigrations(life, c)
	const base = "/api/user/teams/{id}/migrations"
	cfg := shared.HandlerConfig{HumanOnly: true, RateLimiter: c.ApiLimiter}
	for _, route := range []string{"GET " + base, "POST " + base, "GET " + base + "/{jobID}", "DELETE " + base + "/{jobID}", "PUT " + base + "/{jobID}/chunks", "POST " + base + "/{jobID}/validate", "POST " + base + "/{jobID}/start", "GET " + base + "/{jobID}/download"} {
		mux.HandleFunc(route, c.Handler(cfg, m.serve))
	}
	m.wg.Go(func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-tick.C:
				m.prune()
			}
		}
	})
	return func(ctx context.Context) error {
		m.mu.Lock()
		cancel()
		m.mu.Unlock()
		done := make(chan struct{})
		go func() { m.wg.Wait(); close(done) }()
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func newMigrations(life context.Context, c *shared.Context) *migrations {
	m := &migrations{ctx: c, root: filepath.Join(c.Config.DataPath, "site-transfers"), limit: int64(c.Config.ImportMaxStageBytes), life: life, jobs: map[uuid.UUID]migrationRecord{}, active: map[uuid.UUID]context.CancelFunc{}}
	if m.limit <= 0 {
		m.limit = 100 << 30
	}
	entries, err := os.ReadDir(m.root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		shared.LoggerFromContext(life).Warn("Cannot read migration directory")
	}
	for _, entry := range entries {
		id, err := uuid.Parse(entry.Name())
		if err != nil || id.String() != entry.Name() || !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(m.path(id, "state.json"))
		var r migrationRecord
		if err != nil || json.Unmarshal(data, &r) != nil || r.Job.ID != id {
			continue
		}
		// Never restart a write without the owner's explicit selection.
		switch r.Job.Status {
		case "pending", "running":
			r.Job.Status = importResult(r.Job.Sites, true)
		case "validating":
			// The complete upload remains available for prefix verification.
			if err := os.RemoveAll(m.path(id, stageName)); err == nil {
				r.Job.Status = "uploading"
			} else {
				r.Job.Status = "failed"
			}
		}
		m.jobs[id] = r
		m.releaseFiles(r)
	}
	m.prune()
	return m
}

func (m *migrations) path(id uuid.UUID, name string) string {
	return filepath.Join(m.root, id.String(), name)
}

// Only expose job state once the replacement is durable across process restarts.
// Callers hold mu and treat stored slices as immutable.
func (m *migrations) save(r migrationRecord) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	id := r.Job.ID
	temp := m.path(id, "state.tmp")
	if err = os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	if err = os.Rename(temp, m.path(id, "state.json")); err != nil {
		return err
	}
	// A running import may still update its next site after this checkpoint.
	r.Job.Sites = slices.Clone(r.Job.Sites)
	m.jobs[id] = r
	return nil
}
func (m *migrations) prune() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.jobs {
		if !time.Now().Before(r.Job.ExpiresAt) {
			m.discard(id)
		}
	}
}

func (m *migrations) discard(id uuid.UUID) {
	if stop := m.active[id]; stop != nil {
		stop()
	}
	delete(m.jobs, id)
	if m.active[id] == nil {
		m.remove(id)
	}
}

func (m *migrations) remove(id uuid.UUID) {
	if err := os.RemoveAll(m.path(id, "")); err != nil {
		shared.LoggerFromContext(m.life).Warn("Migration cleanup failed", "job_id", id)
	}
}

func (m *migrations) owned(ctx context.Context, team, actor uuid.UUID) bool {
	active, err := m.ctx.Store.GetActiveTenantID(ctx, actor)
	if err != nil || active != team {
		return false
	}
	role, err := m.ctx.Store.GetTenantRole(ctx, team, actor)
	return err == nil && role == database.TenantRoleOwner
}

func (m *migrations) limits(ctx context.Context, team uuid.UUID) (int, int) {
	limits := m.ctx.Limits()
	days := m.ctx.Config.DataRetentionDays
	if m.ctx.Config.CloudHosted && !limits.TeamBypassesCloudLimits(ctx, team) {
		if n := limits.TeamEntitlements(ctx, team).MaxRetentionDays; n > 0 {
			days = n
		}
	}
	return limits.TeamSiteLimit(ctx, team), days
}

func (m *migrations) reviewSite(ctx context.Context, s database.PortableSite, days int) (migrationSite, error) {
	domain, msg := normalizeSiteDomain(s.Domain)
	if msg != "" || domain != s.Domain {
		return migrationSite{}, database.ErrInvalidArchive
	}
	other, err := m.ctx.Store.FindSiteByDomain(ctx, domain)
	if err != nil {
		return migrationSite{}, err
	}
	status := "ready"
	if other != nil {
		status = "exists"
	} else if days > 0 && s.FirstDay != "" && s.FirstDay < time.Now().UTC().AddDate(0, 0, -days).Format(time.DateOnly) {
		status = "retention"
	}
	return migrationSite{ID: s.ID, Domain: s.Domain, Rows: s.Rows, FirstDay: s.FirstDay, LastDay: s.LastDay, Status: status}, nil
}

// A retry can cover a subset of a partial import. Keep earlier successes and
// outstanding failures visible, ignoring sites the owner never selected.
func importResult(sites []migrationSite, failed bool) string {
	completed := false
	for _, site := range sites {
		completed = completed || site.Status == "completed"
		failed = failed || site.Status == "failed"
	}
	if !completed {
		return "failed"
	}
	if failed {
		return "partial"
	}
	return "completed"
}

// Run at most one expensive action per team. The worker owns its mutable
// snapshot. Readers see only immutable checkpoints, including per-site results.
func (m *migrations) run(r migrationRecord, previous string, work func(context.Context, *migrationRecord) error) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := r.Job.ID
	old, exists := m.jobs[id]
	if !exists || old.Job.Status != previous || old.Job.Received != r.Job.Received || !slices.Equal(old.Job.Sites, r.Job.Sites) {
		return http.StatusConflict
	}
	return m.launchLocked(r, work)
}

func (m *migrations) launchLocked(r migrationRecord, work func(context.Context, *migrationRecord) error) int {
	id := r.Job.ID
	if m.life.Err() != nil || !time.Now().Before(r.Job.ExpiresAt) {
		return http.StatusConflict
	}
	for busy := range m.active {
		if m.jobs[busy].Team == r.Team {
			return http.StatusConflict
		}
	}
	if err := m.save(r); err != nil {
		return http.StatusInsufficientStorage
	}
	ctx, cancel := context.WithDeadline(m.life, r.Job.ExpiresAt)
	m.active[id] = cancel
	m.wg.Go(func() {
		defer cancel()
		r.Job.Sites = slices.Clone(r.Job.Sites)
		err := work(ctx, &r)
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.active, id)
		if _, exists := m.jobs[id]; !exists {
			m.remove(id)
			return
		}
		if err != nil {
			shared.LoggerFromContext(ctx).Warn("Migration action failed", "job_id", id, "direction", r.Job.Direction)
			r.Job.Status = importResult(r.Job.Sites, true)
		}
		if r.Job.Status == "completed" {
			r.Captures = nil
		}
		if err := m.save(r); err != nil {
			r.Job.Status = "failed"
			m.jobs[id] = r
			shared.LoggerFromContext(ctx).Warn("Cannot persist migration status", "job_id", id)
			return
		}
		m.releaseFiles(r)
	})
	return http.StatusAccepted
}

// Keep the upload until validation is durably recorded. Retries only need
// the verified tables. Completed jobs keep a receipt without the site data.
func (m *migrations) releaseFiles(r migrationRecord) {
	switch r.Job.Status {
	case "uploading", "validating", "ready":
		return
	}
	id := r.Job.ID
	if err := os.Remove(m.path(id, archiveName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		shared.LoggerFromContext(m.life).Warn("Cannot remove migration archive", "job_id", id)
	}
	if len(r.Captures) == 0 {
		if err := os.RemoveAll(m.path(id, stageName)); err != nil {
			shared.LoggerFromContext(m.life).Warn("Cannot remove migration staging data", "job_id", id)
		}
	}
}
