// Package analyticstools defines HitKeep's read-only AI tools once and adapts
// them to every surface that offers them: Ask AI and Opportunities through
// GoAI, and external assistants through MCP.
package analyticstools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	goaisdk "github.com/zendev-sh/goai"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
)

// Tool is one read-only, aggregate-only tool.
type Tool struct {
	Name        string
	Title       string
	Description string
	// UnfilteredOnly reports cannot honor pinned dashboard filters.
	UnfilteredOnly bool

	goai func(Scope) goaisdk.Tool
	mcp  func(*mcp.Server, Scope)
}

// Scope decides which site a call reads and which range it may read.
type Scope struct {
	// SiteID binds every call to one site and hides site_id from the model.
	// Leave it zero to let each call name a site, which Resolve authorizes.
	SiteID uuid.UUID
	// Resolve authorizes the caller for a site and returns its stores. Its
	// errors are shown to the caller, so keep internal details out of them.
	Resolve func(ctx context.Context, siteID uuid.UUID) (Site, error)
	// From and To are the default range when a call names none.
	From, To time.Time
	// LockRange pins every call to From and To and hides range inputs.
	LockRange    bool
	MaxRangeDays int
	// Filters apply to every filterable call, ahead of the call's own.
	Filters []api.Filter
}

// Site is an authorized site and the stores that hold its data.
type Site struct {
	TeamID uuid.UUID
	// Recheck verifies that the authenticated principal still has the original site's access.
	Recheck func(context.Context) error
	// CheckImports is a separate, narrower grant. Nil denies access.
	CheckImports func(context.Context) error
	ID           uuid.UUID
	UserID       uuid.UUID
	// Control holds team state: annotations, QR codes, integrations, and
	// Opportunities. Analytics holds hits.
	Control   *database.Store
	Analytics *database.Store
}

// Call is one authorized call against one site and range.
type Call struct {
	Site
	From, To     time.Time
	Filters      []api.Filter
	RangeLocked  bool
	MaxRangeDays int
}

// Target is embedded by every site-scoped tool input.
type Target struct {
	SiteID string `json:"site_id" jsonschema:"Site UUID."`
	From   string `json:"from,omitempty" jsonschema:"RFC3339 start (default: current range or 30d before to)."`
	To     string `json:"to,omitempty" jsonschema:"RFC3339 end (default: current range or now)."`
}

func (t Target) target() Target { return t }

type targeted interface{ target() Target }

type filtered interface{ filterSet() FilterSet }

func requiresUnfiltered(in any) bool {
	switch in.(type) {
	case filtered, segmentCatalogInput:
		return false
	case targeted:
		return true
	default:
		return false
	}
}

var (
	readOnly          = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false)}
	readOnlyOpenWorld = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(true)}
)

// Define builds a Tool. Inputs that embed Target read one authorized site.
func Define[In, Out any](name, title, description string, run func(context.Context, Call, In) (Out, error)) Tool {
	return define(name, title, description, false, run)
}

// define also takes openWorld, which marks tools that fetch outside HitKeep.
func define[In, Out any](name, title, description string, openWorld bool, run func(context.Context, Call, In) (Out, error)) Tool {
	var input In
	// Ask AI uses the same schema for every site. Only cache the schema,
	// never the execution closure, which captures the caller's scope.
	askSchema := sync.OnceValue(func() json.RawMessage { return goaiSchema[In](true, false) })
	return Tool{
		Name:           name,
		Title:          title,
		Description:    description,
		UnfilteredOnly: requiresUnfiltered(input),
		goai: func(scope Scope) goaisdk.Tool {
			var schema json.RawMessage
			if scope.SiteID != uuid.Nil && !scope.LockRange {
				schema = slices.Clone(askSchema())
			} else {
				schema = goaiSchema[In](scope.SiteID != uuid.Nil, scope.LockRange)
			}
			return goaisdk.Tool{
				Name:        name,
				Description: description,
				InputSchema: schema,
				Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
					var in In
					if len(raw) > 0 {
						if err := json.UnmarshalStrict(raw, &in); err != nil {
							return "", InvalidInput("invalid tool input")
						}
					}
					call, err := scope.call(ctx, in)
					if err != nil {
						return "", modelSafe(name, err)
					}
					out, err := run(ctx, call, in)
					if err != nil {
						return "", modelSafe(name, err)
					}
					// The evidence ID is the tool name, so Ask AI and Opportunities
					// can check citations against the tools that actually ran.
					encoded, err := json.Marshal(map[string]any{"evidence_id": name, "data": out})
					if err != nil {
						return "", errors.New("encode tool result")
					}
					return string(encoded), nil
				},
			}
		},
		mcp: func(server *mcp.Server, scope Scope) {
			annotations := readOnly
			if openWorld {
				annotations = readOnlyOpenWorld
			}
			mcp.AddTool(server, &mcp.Tool{Name: name, Title: title, Description: description, Annotations: annotations},
				func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
					var zero Out
					call, err := scope.call(ctx, in)
					if err != nil {
						return nil, zero, err
					}
					out, err := run(ctx, call, in)
					return nil, out, err
				})
		},
	}
}

// shownError is an error whose message is safe for the model: an input it
// can correct, or an authorization outcome.
type shownError struct {
	err     error
	invalid bool
}

func (e shownError) Error() string { return e.err.Error() }
func (e shownError) Unwrap() error { return e.err }

// InvalidInput reports a tool input the caller can correct.
func InvalidInput(format string, args ...any) error {
	return shownError{err: fmt.Errorf(format, args...), invalid: true}
}

// IsInvalidInput distinguishes correctable arguments from authorization outcomes.
func IsInvalidInput(err error) bool {
	e, ok := errors.AsType[shownError](err)
	return ok && e.invalid
}

// modelSafe keeps store, network, and other internal errors on the server:
// tool results reach the model provider, which is outside HitKeep.
func modelSafe(tool string, err error) error {
	if _, ok := errors.AsType[shownError](err); ok {
		return err
	}
	slog.Warn("AI tool failed", "tool", tool, "error", err)
	return errors.New("these analytics could not be read; answer without them or try other inputs")
}

// GoAI adapts tools for a GoAI tool loop under one scope.
func GoAI(scope Scope, tools ...Tool) []goaisdk.Tool {
	out := make([]goaisdk.Tool, 0, len(tools))
	for _, tool := range tools {
		out = append(out, tool.goai(scope))
	}
	return out
}

// RegisterMCP adds tools to an MCP server under one scope.
func RegisterMCP(server *mcp.Server, scope Scope, tools ...Tool) {
	for _, tool := range tools {
		tool.mcp(server, scope)
	}
}

func (s Scope) call(ctx context.Context, in any) (Call, error) {
	t, ok := in.(targeted)
	if !ok {
		return Call{MaxRangeDays: s.MaxRangeDays}, nil
	}
	target := t.target()
	siteID := s.SiteID
	if siteID == uuid.Nil {
		parsed, err := uuid.Parse(strings.TrimSpace(target.SiteID))
		if err != nil {
			return Call{}, InvalidInput("invalid site_id")
		}
		siteID = parsed
	}
	var from, to time.Time
	if _, current := in.(SiteInput); !current {
		var err error
		from, to, err = s.window(target)
		if err != nil {
			return Call{}, err
		}
	}
	var set FilterSet
	if f, ok := in.(filtered); ok {
		set = f.filterSet()
	} else if len(s.Filters) > 0 && requiresUnfiltered(in) {
		return Call{}, InvalidInput("this report does not support the active dashboard filters")
	}
	if s.Resolve == nil {
		return Call{}, errors.New("analytics store unavailable")
	}
	site, err := s.Resolve(ctx, siteID)
	if err != nil {
		return Call{}, shownError{err: err}
	}
	var saved []api.Filter
	if set.SegmentName != nil {
		if site.Control == nil {
			return Call{}, InvalidInput("saved segment unavailable")
		}
		segment, err := site.Control.SavedSegmentByName(ctx, siteID, *set.SegmentName)
		if err != nil || !agentSegment(segment) {
			return Call{}, InvalidInput("saved segment unavailable or unsupported")
		}
		saved = segment.Filters
	}
	// Existing dashboard bookmarks can exceed the tool budget until a tool adds rules.
	if additional := len(saved) + len(set.Filters); additional > 0 && additional+len(s.Filters) > 12 {
		return Call{}, InvalidInput("at most 12 combined filters are supported when adding tool filters")
	}
	explicit, err := parseFilters(set.Filters)
	if err != nil {
		return Call{}, err
	}
	return Call{
		Site:         site,
		From:         from,
		To:           to,
		Filters:      slices.Concat(s.Filters, saved, explicit),
		RangeLocked:  s.LockRange,
		MaxRangeDays: s.MaxRangeDays,
	}, nil
}

func (s Scope) window(target Target) (time.Time, time.Time, error) {
	named := strings.TrimSpace(target.From) != "" || strings.TrimSpace(target.To) != ""
	if !s.From.IsZero() && (s.LockRange || !named) {
		return s.From, s.To, nil
	}
	return parseRange(target.From, target.To, s.MaxRangeDays)
}

// A bound scope decides these inputs instead of the model.
var (
	siteInputs  = []string{"site_id"}
	rangeInputs = []string{"from", "to", "compare_from", "compare_to"}
)

func goaiSchema[In any](boundSite, lockRange bool) json.RawMessage {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic("analyticstools: input schema: " + err.Error())
	}
	if boundSite {
		dropInputs(schema, siteInputs)
	}
	if lockRange {
		dropInputs(schema, rangeInputs)
	}
	portable(schema)
	raw, err := json.Marshal(schema)
	if err != nil {
		panic("analyticstools: encode input schema: " + err.Error())
	}
	return raw
}

// portable drops "null" from type unions such as a Go slice's
// ["null","array"]: some providers, Gemini among them, reject union types in
// tool schemas. Omitting an optional input means the same as null.
func portable(schema *jsonschema.Schema) {
	if schema == nil {
		return
	}
	if types := slices.DeleteFunc(slices.Clone(schema.Types), func(t string) bool { return t == "null" }); len(schema.Types) > 1 && len(types) == 1 {
		schema.Type, schema.Types = types[0], nil
	}
	portable(schema.Items)
	for _, property := range schema.Properties {
		portable(property)
	}
}

func dropInputs(schema *jsonschema.Schema, names []string) {
	for _, name := range names {
		delete(schema.Properties, name)
	}
	schema.Required = slices.DeleteFunc(schema.Required, func(name string) bool { return slices.Contains(names, name) })
}
