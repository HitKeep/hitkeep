package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"hitkeep/api"
)

var ErrSearchConsoleLandingUnavailable = errors.New("landing page or coverage unavailable")

type SearchConsoleLandingParams struct {
	From, To        time.Time
	MappingRevision uuid.UUID
	Page            string
	GoalID          uuid.UUID
}

func (p SearchConsoleLandingParams) Valid() bool {
	dates := SearchConsolePerformanceParams{From: p.From, To: p.To}
	return p.MappingRevision != uuid.Nil && dates.Valid(SearchConsoleScopeOverall) &&
		len(p.Page) > 0 && len(p.Page) <= 4096 && !strings.ContainsFunc(p.Page, unicode.IsSpace)
}

// Ingest strips www. and browser query strings. Never assign a site/path
// aggregate to a query, fragment, port or encoded path variant.
func landingPath(page, domain, property string) string {
	u, err := url.Parse(page)
	if err != nil || domain == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		u.Host == "" || u.Host != u.Hostname() || strings.ContainsAny(page, "?#%") ||
		strings.TrimPrefix(strings.ToLower(u.Host), "www.") != domain {
		return ""
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if root, ok := strings.CutPrefix(property, "sc-domain:"); ok {
		if root == "" || (domain != root && !strings.HasSuffix(domain, "."+root)) {
			return ""
		}
	} else {
		prefix, err := url.Parse(property)
		if err != nil || prefix.User != nil || prefix.Scheme != u.Scheme || !strings.EqualFold(prefix.Host, u.Host) ||
			!strings.HasPrefix(u.EscapedPath(), prefix.EscapedPath()) {
			return ""
		}
	}
	if u.EscapedPath() != u.Path || strings.Contains(u.Path, "//") ||
		(u.Path != "/" && path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/")) {
		return ""
	}
	return u.Path
}

type landingWindow struct {
	first, start, end time.Time // instants, end exclusive
	days              int
}

func (p SearchConsoleLandingParams) window(site api.Site, now time.Time) (landingWindow, error) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return landingWindow{}, err
	}
	days := int(p.To.Sub(p.From)/(24*time.Hour)) + 1
	start := time.Date(p.From.Year(), p.From.Month(), p.From.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, days)
	first := start.AddDate(0, 0, -days)
	// The retention worker cuts raw hits and events at an instant, not
	// midnight. Discard a partially retained day even before the next prune.
	earliest := site.CreatedAt
	if cutoff := RetentionCutoff(now, site.DataRetentionDays); cutoff.After(earliest) {
		earliest = cutoff
	}
	if site.CreatedAt.IsZero() || start.Before(earliest) || end.After(now) {
		return landingWindow{}, ErrSearchConsoleLandingUnavailable
	}
	if first.Before(earliest) {
		first = start
	}
	return landingWindow{first.UTC(), start.UTC(), end.UTC(), days}, nil
}

// GetSearchConsoleLandings uses the owning tenant's snapshot for both the
// selected page check and native outcomes. Never pass search filters to hits.
func (s *Store) GetSearchConsoleLandings(ctx context.Context, site api.Site, mapping GoogleSearchConsoleSiteMapping, p SearchConsoleLandingParams) (api.SearchConsoleLandings, error) {
	var report api.SearchConsoleLandings
	key := SearchConsoleV2Key{SiteID: site.ID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: SearchConsoleScopeOverall}
	if !key.valid() || !p.Valid() || mapping.SiteID != site.ID || mapping.Revision != p.MappingRevision {
		return report, ErrSearchConsoleLandingUnavailable
	}
	landing := landingPath(p.Page, site.Domain, mapping.PropertyURI)
	if landing == "" {
		return report, ErrSearchConsoleLandingUnavailable
	}
	window, err := p.window(site, time.Now())
	if err != nil {
		return report, err
	}
	err = s.Transact(ctx, func(tx *sql.Tx) error {
		var goal api.Goal
		if p.GoalID != uuid.Nil {
			err := tx.QueryRowContext(ctx, `SELECT type, value FROM goals WHERE site_id = ? AND id = ?`,
				site.ID, p.GoalID).Scan(&goal.Type, &goal.Value)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrGoalNotFound
			}
			if err != nil {
				return err
			}
			report.GoalID = &p.GoalID
		}
		if err := window.checkPages(ctx, tx, key, p, site.Domain, landing); err != nil {
			return err
		}
		if err := window.checkHits(ctx, tx, site, landing); err != nil {
			return err
		}
		report.MappingRevision = key.Revision
		report.DataSource = "hitkeep"
		report.Current = api.SearchConsoleLandingPeriod{From: api.NewDateOnly(p.From), To: api.NewDateOnly(p.To)}
		if window.first.Before(window.start) {
			report.Previous = &api.SearchConsoleLandingPeriod{
				From: api.NewDateOnly(p.From.AddDate(0, 0, -window.days)), To: api.NewDateOnly(p.From.AddDate(0, 0, -1)),
			}
		}
		return window.readOutcomes(ctx, tx, site.ID, landing, goal, &report)
	})
	if err != nil {
		return api.SearchConsoleLandings{}, err
	}
	return report, nil
}

// The overall pages dataset, independently of any selected scope, must
// cover the dates. Other active page-bearing rows can veto a match, never
// establish one. Only booleans leave DuckDB, even for a domain property.
func (w *landingWindow) checkPages(ctx context.Context, tx *sql.Tx, key SearchConsoleV2Key, p SearchConsoleLandingParams, host, landing string) error {
	first := p.From
	if w.first.Before(w.start) {
		first = p.From.AddDate(0, 0, -w.days)
	}
	cells, err := searchConsoleV2Coverage(ctx, tx, key, first, p.To, uuid.Nil)
	if err != nil {
		return err
	}
	settled, err := settledSearchConsoleDays(ctx, tx, key, first, p.To, cells)
	if err != nil {
		return err
	}
	if performancePeriod(cells, settled, key.Scope, "pages", p.From, w.days).coverage.Partial {
		return ErrSearchConsoleLandingUnavailable
	}
	if first.Before(p.From) && performancePeriod(cells, settled, key.Scope, "pages", first, w.days).coverage.Partial {
		first = p.From
	}
	hostPattern := `^(?i:https?://(?:www\.)?` + regexp.QuoteMeta(host) + `\.?(?::[0-9]+)?)`
	pathPattern := landingPathPattern(landing)
	// The tracker sees the browser's resolved pathname. For a same-host
	// dot segment, capture only the path after the initial slash. Fold
	// segments onto a stack, preserving empty segments and the trailing
	// slash implied by a final "." or "..". Never decode the full URL.
	dotPath := hostPattern + `/((?:[^?#]*/)?(?:\.|%2[eE]){1,2}(?:/[^?#]*)?)(?:[?#]|$)`
	var current, previous bool
	err = tx.QueryRowContext(ctx, `
		WITH pages AS (
			SELECT c.date >= $6::DATE AS recent, f.page = $7 AS exact_page,
				c.scope = 'overall' AND c.dataset = 'pages' AS eligible,
				regexp_matches(f.page, $8) AS direct_match,
				CASE WHEN contains(f.page, '/.') OR contains(f.page, '/%2') THEN
					regexp_replace(regexp_extract(f.page, $9, 1), '(?i:%2e)', '.', 'g')
				END AS dot_path
			FROM search_console_v2_cells c
			JOIN search_console_v2_facts f USING (site_id, scope, generation, date, dataset)
			WHERE c.site_id = $1 AND c.property_uri = $2 AND c.mapping_revision = $3
				AND c.published_at IS NOT NULL AND c.retired_at IS NULL
				AND c.date BETWEEN $4::DATE AND $5::DATE AND c.dataset IN ('pages', 'detail')
		), candidates AS (
			SELECT recent, exact_page, eligible FROM pages
			WHERE direct_match OR CASE WHEN dot_path <> '' THEN regexp_matches(
				list_reduce(
					string_split(regexp_replace(dot_path, '(^|/)\.{1,2}$', '\0/'), '/'),
					lambda stack, segment: CASE segment
						WHEN '.' THEN stack
						WHEN '..' THEN regexp_replace(stack, '/[^/]*$', '')
						ELSE stack || '/' || segment
					END, ''
				), $10)
			END
		)
		SELECT count(*) FILTER (recent AND exact_page AND eligible) > 0 AND count(*) FILTER (recent AND NOT exact_page) = 0,
			count(*) FILTER (NOT recent AND exact_page AND eligible) > 0 AND count(*) FILTER (NOT recent AND NOT exact_page) = 0
		FROM candidates`, key.SiteID, key.PropertyURI, key.Revision, first, p.To, p.From, p.Page,
		hostPattern+pathPattern, dotPath, "^"+pathPattern).Scan(&current, &previous)
	if err != nil {
		return err
	}
	return w.requireCoverage(current, previous)
}

// Match aliases without decoding arbitrary saved URLs (including malformed
// escapes and private query values). The selected path is plain ASCII.
// Preserve path case while accepting either case for hex digits.
func landingPathPattern(landing string) string {
	var pattern strings.Builder
	for _, ch := range strings.TrimSuffix(landing, "/") {
		pattern.WriteString(fmt.Sprintf(`(?:%s|(?i:%%%02X))`, regexp.QuoteMeta(string(ch)), ch))
	}
	pattern.WriteString(`(?:/|(?i:%2f))?([?#]|$)`)
	return pattern.String()
}

func (w *landingWindow) requireCoverage(current, previous bool) error {
	if !current {
		return ErrSearchConsoleLandingUnavailable
	}
	if !previous {
		w.first = w.start
	}
	return nil
}
