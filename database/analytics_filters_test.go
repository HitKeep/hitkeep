package database

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestLandingFilterIncludesLaterHits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	session := uuid.New()
	start := time.Now().UTC()
	for _, h := range []api.Hit{
		{SessionID: session, Path: "/landing", Timestamp: start},
		{SessionID: session, Path: "/later", Timestamp: start.Add(time.Minute)},
		{SessionID: uuid.New(), Path: "/later", Timestamp: start},
		{SessionID: uuid.New(), Path: " ", Timestamp: start},
	} {
		h.SiteID, h.PageID = site.ID, uuid.New()
		if err := store.CreateHit(ctx, &h); err != nil {
			t.Fatal(err)
		}
	}
	for value, want := range map[string]int{"/landing": 2, " UNKNOWN ": 1, "(unknown)": 1} {
		clause, args := buildHitFilter("landing", value, "h", false)
		var count int
		if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM hits h WHERE h.site_id = ?"+clause, append([]any{site.ID}, args...)...).Scan(&count); err != nil || count != want {
			t.Fatalf("landing %q cohort count=%d, want %d, err=%v", value, count, want, err)
		}
	}
}

func TestBuildHitFilter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		field      string
		value      string
		wantClause string
		wantArgs   []any
	}{
		{
			name:       "utm source",
			field:      "utm_source",
			value:      "newsletter",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_source), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"newsletter"},
		},
		{
			name:       "utm campaign unspecified",
			field:      "utm_campaign",
			value:      "unspecified",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"(Unspecified)"},
		},
		{
			name:       "utm campaign parenthesized unspecified",
			field:      "utm_campaign",
			value:      "(unspecified)",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"(Unspecified)"},
		},
		{
			name:       "language base code",
			field:      "language",
			value:      "de-DE",
			wantClause: " AND hk_language(h.language) = ?",
			wantArgs:   []any{"de"},
		},
		{
			name:       "language underscore code",
			field:      "language",
			value:      "en_US",
			wantClause: " AND hk_language(h.language) = ?",
			wantArgs:   []any{"en"},
		},
		{
			name:       "device",
			field:      "device",
			value:      "Mobile",
			wantClause: " AND (h.device_type = ? OR (h.device_type IS NULL AND hk_device(h.user_agent, h.viewport_width) = ?))",
			wantArgs:   []any{"Mobile", "Mobile"},
		},
		{
			name:       "hostname",
			field:      "hostname",
			value:      "blog.example.com",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.hostname), ''), '(Unknown Host)') = ?",
			wantArgs:   []any{"blog.example.com"},
		},
		{
			name:  "referrer host",
			field: "referrer_host",
			value: "www.Google.com",
			wantClause: ` AND CASE
		WHEN hk_external_referrer(h.referrer, h.site_id) IS NULL THEN NULL
		WHEN h.referrer IS NULL OR NULLIF(TRIM(h.referrer), '') IS NULL THEN '(Direct)'
		WHEN lower(h.referrer) LIKE 'http%' THEN regexp_replace(regexp_extract(lower(h.referrer), 'https?://([^/:?#]+)', 1), '^www\.', '')
		ELSE regexp_replace(lower(TRIM(h.referrer)), '^www\.', '')
	END = ?`,
			wantArgs: []any{"google.com"},
		},
		{
			name:       "AI bot",
			field:      "ai_bot",
			value:      "GPTBot",
			wantClause: " AND hk_ai_bot(h.user_agent) = ?",
			wantArgs:   []any{"GPTBot"},
		},
		{
			name:       "AI source",
			field:      "ai_source",
			value:      "ChatGPT",
			wantClause: " AND hk_ai_source(h.referrer) = ?",
			wantArgs:   []any{"ChatGPT"},
		},
		{name: "AI source none", field: "ai_source", value: "(None)", wantClause: " AND hk_ai_source(h.referrer) IS NULL"},
		{name: "AI source none alias", field: "ai_source", value: " nOnE ", wantClause: " AND hk_ai_source(h.referrer) IS NULL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clause, args := buildHitFilter(tt.field, tt.value, "h", false)
			if clause != tt.wantClause {
				t.Fatalf("unexpected clause: got %q want %q", clause, tt.wantClause)
			}
			if !slices.Equal(args, tt.wantArgs) {
				t.Fatalf("unexpected args: got %#v want %#v", args, tt.wantArgs)
			}
		})
	}
}

func TestBuildHitFiltersIncludesUTMClauses(t *testing.T) {
	t.Parallel()
	filters := []api.Filter{
		{Type: "utm_medium", Value: "paid"},
		{Type: "path", Value: "/pricing"},
	}
	clause, args := buildHitFilters(filters, "h")
	wantClause := " AND COALESCE(NULLIF(TRIM(h.utm_medium), ''), '(Unspecified)') = ? AND h.path = ?"
	if clause != wantClause {
		t.Fatalf("unexpected clause: got %q want %q", clause, wantClause)
	}
	if !slices.Equal(args, []any{"paid", "/pricing"}) {
		t.Fatalf("unexpected args: got %#v want %#v", args, []any{"paid", "/pricing"})
	}
}
