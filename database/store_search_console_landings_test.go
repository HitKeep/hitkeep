package database

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestLandingHostAndPath(t *testing.T) {
	const domain = "news.example.test"
	const property = "sc-domain:example.test"
	for _, page := range []string{
		"https://other.example.test/news", "https://example.test/news", "https://news.example.test.evil.test/news",
		"https://news.example.test/news?q=1", "https://news.example.test/news?", "https://news.example.test/news#",
		"https://user@news.example.test/news", "https://news.example.test:8080/news", "https://news.example.test/%6eews",
		"https://news.example.test/./news", "https://news.example.test//news", "https://news.example.test/../news",
		"/news", "ftp://news.example.test/news",
	} {
		if landingPath(page, domain, property) != "" {
			t.Errorf("accepted ambiguous or foreign URL %q", page)
		}
	}
	const page = "https://www.news.example.test/Case/"
	if landingPath(page, domain, property) != "/Case/" || landingPath(page, "", property) != "" ||
		landingPath(page, domain, "sc-domain:ample.test") != "" ||
		landingPath(page, domain, "https://www.news.example.test/other/") != "" ||
		landingPath(page, domain, "https://www.news.example.test/") != "/Case/" {
		t.Fatal("unexpected host, prefix or path normalization")
	}
}

func TestLandingPacificRetentionAndDST(t *testing.T) {
	for _, tc := range []struct {
		day, midnight string
		hours         int
	}{
		{"2026-03-08", "2026-03-08T08:00:00Z", 23},
		{"2026-11-01", "2026-11-01T07:00:00Z", 25},
	} {
		day, err := time.Parse(time.DateOnly, tc.day)
		if err != nil {
			t.Fatal(err)
		}
		start, err := time.Parse(time.RFC3339, tc.midnight)
		if err != nil {
			t.Fatal(err)
		}
		p := SearchConsoleLandingParams{From: day, To: day}
		site := api.Site{CreatedAt: day.AddDate(-1, 0, 0)}
		end := start.Add(time.Duration(tc.hours) * time.Hour)
		w, err := p.window(site, end)
		if err != nil || !w.start.Equal(start) || !w.end.Equal(end) || !w.first.Equal(start.Add(-24*time.Hour)) {
			t.Fatalf("wrong Pacific bounds for %s: %+v %v", tc.day, w, err)
		}
		if _, err := p.window(site, end.Add(-time.Second)); !errors.Is(err, ErrSearchConsoleLandingUnavailable) {
			t.Fatal("accepted an unfinished date")
		}
		site.DataRetentionDays = 30
		// Exercise an operator clock in a zone that changed offsets during
		// retention. Pruning always uses the UTC instant.
		loc, err := time.LoadLocation("America/Los_Angeles")
		if err != nil {
			t.Fatal(err)
		}
		now := start.AddDate(0, 0, 30).In(loc)
		w, err = p.window(site, now)
		if err != nil || !w.first.Equal(start) {
			t.Fatal("retention should suppress only the comparison at the cutoff")
		}
		if _, err := p.window(site, now.Add(time.Second)); !errors.Is(err, ErrSearchConsoleLandingUnavailable) {
			t.Fatal("accepted a partially retained date")
		}
		site.CreatedAt = start.Add(time.Second)
		if _, err := p.window(site, now); !errors.Is(err, ErrSearchConsoleLandingUnavailable) {
			t.Fatal("accepted a date before the site existed")
		}
	}
}

const landingURL = "https://news.example.test/story"

func landingFixture(t *testing.T) (*Store, api.Site, GoogleSearchConsoleSiteMapping, SearchConsoleLandingParams) {
	t.Helper()
	store := newSearchConsoleTenantTestStore(t)
	day := time.Date(2025, 11, 2, 0, 0, 0, 0, time.UTC)
	site := api.Site{ID: uuid.New(), Domain: "news.example.test", CreatedAt: day.AddDate(-1, 0, 0)}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertSiteMirror(t.Context(), &site))
	key := searchConsoleV2TestKey(site.ID)
	key.Scope = SearchConsoleScopeOverall
	mapping := GoogleSearchConsoleSiteMapping{SiteID: site.ID, TeamID: uuid.New(), Revision: key.Revision, PropertyURI: key.PropertyURI}
	p := SearchConsoleLandingParams{From: day, To: day, MappingRevision: mapping.Revision, Page: landingURL}
	saved := performanceDay{
		"property": {{Clicks: 999, Impressions: 3000}},
		"pages":    {{Page: landingURL, Clicks: 999, Impressions: 3000}, {Page: "https://elsewhere.example.test/story"}},
	}
	publishPerformance(t, store, key, day.AddDate(0, 0, -1), saved, saved)
	return store, site, mapping, p
}

func landingHit(t *testing.T, s *Store, site api.Site, session uuid.UUID, at, path string) {
	t.Helper()
	requireNoDatabaseGoogleSearchConsoleError(t, s.Exec(t.Context(), `
		INSERT INTO hits(site_id, session_id, page_id, timestamp, path, hostname)
		VALUES (?, ?, uuid(), ?::TIMESTAMPTZ, ?, ?)`, site.ID, session, at, path, site.Domain))
}

func TestLandingSparseAndPopularPathCandidates(t *testing.T) {
	t.Parallel()
	store, site, mapping, p := landingFixture(t)
	ctx := t.Context()
	const popular = "https://news.example.test/popular"
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		UPDATE search_console_v2_facts SET page = ? WHERE page = 'https://elsewhere.example.test/story'`, popular))
	landingHit(t, store, site, uuid.New(), "2025-11-02 06:59:59Z", "/earlier")
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		INSERT INTO hits(site_id, session_id, page_id, timestamp, path, hostname)
		SELECT ?, uuid(), uuid(), '2025-11-02 07:00:00Z', CASE WHEN i = 0 THEN '/story?tag=sample' ELSE '/popular' END, ?
		FROM range(400) r(i)`, site.ID, site.Domain))
	// The rare entry also visits the popular page. Keep that second hit
	// for the one-page count, but never promote it to an entry.
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		INSERT INTO hits(site_id, session_id, page_id, timestamp, path, hostname)
		SELECT site_id, session_id, uuid(), timestamp + INTERVAL '1 second', '/popular', hostname
		FROM hits WHERE path = '/story?tag=sample'`))
	goal := api.Goal{SiteID: site.ID, Name: "Signup", Type: "event", Value: "signup"}
	requireNoDatabaseGoogleSearchConsoleError(t, store.CreateGoal(ctx, &goal))
	p.GoalID = goal.ID
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		INSERT INTO events(site_id, session_id, timestamp, name)
		SELECT site_id, session_id, timestamp + INTERVAL '2 seconds', 'signup'
		FROM hits CROSS JOIN range(2) WHERE path <> '/earlier'`))
	for _, tc := range []struct {
		page              string
		sessions, onePage int64
	}{
		{landingURL, 1, 0},
		{popular, 399, 399},
	} {
		p.Page = tc.page
		got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		cur := got.Current
		if cur.Sessions != tc.sessions || cur.OnePageSessions != tc.onePage ||
			cur.GoalSessions == nil || *cur.GoalSessions != tc.sessions {
			t.Fatalf("wrong outcome for %d entry sessions: %+v", tc.sessions, cur)
		}
	}
}

func TestLandingCandidateEntryTies(t *testing.T) {
	t.Parallel()
	store, site, mapping, p := landingFixture(t)
	ctx := t.Context()
	landingHit(t, store, site, uuid.New(), "2025-11-02 06:59:59Z", "/prior")
	// Insertion order is reversed for both sessions. Only the second
	// session starts on the selected path after ordering by page and hit ID.
	first, second := uuid.New(), uuid.New()
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		INSERT INTO hits(site_id, session_id, page_id, id, timestamp, path, hostname)
		VALUES ($1, $2, $5, $4, '2025-11-02 08:00:00Z', '/story', $8),
		       ($1, $2, $4, $5, '2025-11-02 08:00:00Z', '/other', $8),
		       ($1, $3, $4, $7, '2025-11-02 08:00:00Z', '/other', $8),
		       ($1, $3, $4, $6, '2025-11-02 08:00:00Z', '/story', $8)`,
		site.ID, first, second, uuid.UUID{15: 1}, uuid.UUID{15: 2}, uuid.UUID{15: 3}, uuid.UUID{15: 4}, site.Domain))
	goal := api.Goal{SiteID: site.ID, Name: "Signup", Type: "event", Value: "signup"}
	requireNoDatabaseGoogleSearchConsoleError(t, store.CreateGoal(ctx, &goal))
	p.GoalID = goal.ID
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		INSERT INTO events(site_id, session_id, timestamp, name) VALUES (?, ?, '2025-11-02 08:00:01Z', 'signup')`, site.ID, second))
	got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	if got.Current.Sessions != 1 || got.Current.OnePageSessions != 0 || got.Current.GoalSessions == nil || *got.Current.GoalSessions != 1 {
		t.Fatalf("candidate filtering changed tied entries: %+v", got.Current)
	}
}

func TestLandingFirstHitOnlyAndDistinctGoalSessions(t *testing.T) {
	t.Parallel()
	store, site, mapping, p := landingFixture(t)
	ctx := t.Context()
	prior, crossing, converted, single, later := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	landingHit(t, store, site, prior, "2025-11-01 06:59:59Z", "/prior")
	landingHit(t, store, site, prior, "2025-11-01 07:00:00Z", "/story")
	landingHit(t, store, site, crossing, "2025-11-02 06:59:59Z", "/story")
	landingHit(t, store, site, crossing, "2025-11-02 07:00:00Z", "/story")
	landingHit(t, store, site, converted, "2025-11-02 07:00:00Z", "/story?campaign=sample")
	landingHit(t, store, site, converted, "2025-11-02 07:01:00Z", "/thanks")
	landingHit(t, store, site, converted, "2025-11-02 07:02:00Z", "/thanks")
	landingHit(t, store, site, later, "2025-11-02 08:00:00Z", "/other")
	landingHit(t, store, site, later, "2025-11-02 08:01:00Z", "/story")
	landingHit(t, store, site, single, "2025-11-03 07:59:59Z", "/story")
	landingHit(t, store, site, single, "2025-11-03 08:00:00Z", "/thanks")
	other := api.Site{ID: uuid.New(), Domain: "other.example.test"}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertSiteMirror(ctx, &other))
	landingHit(t, store, other, converted, "2025-11-01 06:00:00Z", "/other")
	landingHit(t, store, other, uuid.New(), "2025-11-02 10:00:00Z", "/story")
	event := func(id, session uuid.UUID, at string) {
		t.Helper()
		requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
			INSERT INTO events(site_id, session_id, timestamp, name) VALUES (?, ?, ?::TIMESTAMPTZ, 'signup')`, id, session, at))
	}
	event(site.ID, converted, "2025-11-02 07:01:00Z")
	event(site.ID, converted, "2025-11-02 07:02:00Z")
	event(site.ID, single, "2025-11-02 10:00:00Z")
	event(site.ID, single, "2025-11-03 07:59:59Z")
	event(site.ID, single, "2025-11-03 08:00:00Z")
	event(other.ID, single, "2025-11-03 07:59:59.5Z")
	event(site.ID, crossing, "2025-11-02 07:00:01Z")
	for _, goal := range []api.Goal{
		{}, {SiteID: site.ID, Name: "Thanks", Type: "path", Value: "/thanks"},
		{SiteID: site.ID, Name: "Signup", Type: "event", Value: "signup"},
	} {
		if goal.Type != "" {
			requireNoDatabaseGoogleSearchConsoleError(t, store.CreateGoal(ctx, &goal))
		}
		p.GoalID = goal.ID
		got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		cur, prev := got.Current, got.Previous
		if got.DataSource != "hitkeep" || got.MappingRevision != mapping.Revision ||
			cur.Sessions != 2 || cur.OnePageSessions != 1 || cur.OnePageRate == nil || *cur.OnePageRate != 0.5 ||
			prev == nil || prev.Sessions != 1 || prev.OnePageSessions != 1 || prev.From != api.NewDateOnly(p.From.AddDate(0, 0, -1)) {
			t.Fatalf("unexpected landing counts: %+v %+v", cur, prev)
		}
		if goal.Type == "" {
			if got.GoalID != nil || cur.GoalSessions != nil || prev.GoalSessions != nil {
				t.Fatal("inferred a goal")
			}
		} else if got.GoalID == nil || *got.GoalID != goal.ID || cur.GoalSessions == nil || *cur.GoalSessions != 1 ||
			prev.GoalSessions == nil || *prev.GoalSessions != 0 {
			t.Fatalf("incorrect %s goal chronology or deduplication", goal.Type)
		}
	}
	foreign := api.Goal{SiteID: other.ID, Name: "Other", Type: "event", Value: "signup"}
	requireNoDatabaseGoogleSearchConsoleError(t, store.CreateGoal(ctx, &foreign))
	p.GoalID = foreign.ID
	if _, err := store.GetSearchConsoleLandings(ctx, site, mapping, p); !errors.Is(err, ErrGoalNotFound) {
		t.Fatalf("accepted foreign goal: %v", err)
	}
}

func TestLandingCoverageAndVariants(t *testing.T) {
	t.Parallel()
	store, site, mapping, p := landingFixture(t)
	ctx := t.Context()
	unavailable := func() {
		t.Helper()
		got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
		if !errors.Is(err, ErrSearchConsoleLandingUnavailable) || got.DataSource != "" {
			t.Fatalf("expected suppressed report, got %+v %v", got, err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, query, args...))
	}
	unavailable()
	landingHit(t, store, site, uuid.New(), "2025-11-01 08:00:00Z", "/other")
	session := uuid.New()
	landingHit(t, store, site, session, "2025-11-02 08:00:00Z", "/other")
	unavailable()
	landingHit(t, store, site, session, "2025-11-02 08:01:00Z", "/story")
	zero, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
	if err != nil || zero.Current.Sessions != 0 || zero.Current.OnePageRate != nil || zero.Previous != nil {
		t.Fatalf("a non-entry path should have zero entries, no rate or comparison: %+v %v", zero, err)
	}
	p.From = p.From.AddDate(0, 0, -1)
	landingHit(t, store, site, uuid.New(), "2025-10-31 08:00:00Z", "/older")
	exec("DELETE FROM hits WHERE timestamp < '2025-11-02 07:00:00Z' AND path = '/other'")
	unavailable() // A whole site day is absent.
	p.From = p.To
	for _, host := range []any{nil, "", "other.example.test"} {
		exec("UPDATE hits SET hostname = ? WHERE path = '/story'", host)
		unavailable()
	}
	exec("UPDATE hits SET hostname = ? WHERE path = '/story'", site.Domain)
	p.Page = "https://news.example.test/other"
	unavailable() // Tracked but absent from saved pages.
	p.Page = landingURL
	key := SearchConsoleV2Key{SiteID: site.ID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: SearchConsoleScopeOverall}
	pending := beginSearchConsoleV2(t, store, key, p.From, p.To)
	stageSearchConsoleV2(t, store, pending, p.From, "pages", SearchConsoleV2Fact{Page: landingURL + "?a=1"})
	if _, err := store.GetSearchConsoleLandings(ctx, site, mapping, p); err != nil {
		t.Fatalf("staged variant affected published data: %v", err)
	}
	const alternate = "https://elsewhere.example.test/story"
	for _, variant := range []string{landingURL + "?a=1", landingURL + "#a", landingURL + "/",
		"http://news.example.test/story", "https://www.news.example.test/story", "https://news.example.test/%73tory",
		"https://news.example.test/st%6fry?sample=%ff"} {
		exec("UPDATE search_console_v2_facts SET page = ? WHERE page = ? AND date = ?", variant, alternate, p.To)
		unavailable()
		exec("UPDATE search_console_v2_facts SET page = ? WHERE page = ? AND date = ?", alternate, variant, p.To)
	}
	// A differing URL on a published detail row can veto the match without
	// ever using the query text or counting those facts as native traffic.
	saved := performanceDay{
		"property": {{Clicks: 10, Impressions: 20}},
		"pages":    {{Page: landingURL, Clicks: 5, Impressions: 10}},
		"detail":   {{Page: landingURL + "?alternate", Query: "synthetic", Device: "MOBILE", Country: "USA"}},
	}
	publishPerformance(t, store, key, p.From, saved)
	unavailable()
	delete(saved, "detail")
	publishPerformance(t, store, key, p.From, saved)
	if _, err := store.GetSearchConsoleLandings(ctx, site, mapping, p); err != nil {
		t.Fatalf("superseded variant affected active pages: %v", err)
	}
	exec("UPDATE search_console_v2_cells SET truncated = TRUE WHERE dataset = 'pages' AND published_at IS NOT NULL")
	unavailable()
	exec("UPDATE search_console_v2_cells SET truncated = FALSE, retired_at = now() WHERE dataset = 'pages' AND published_at IS NOT NULL")
	unavailable()
}

func TestLandingDotSegmentAliases(t *testing.T) {
	t.Parallel()
	store, site, mapping, p := landingFixture(t)
	ctx := t.Context()
	landingHit(t, store, site, uuid.New(), "2025-11-01 06:59:59Z", "/earlier")
	landingHit(t, store, site, uuid.New(), "2025-11-01 07:00:00Z", "/story")
	landingHit(t, store, site, uuid.New(), "2025-11-02 07:00:00Z", "/story")
	setAlternate := func(day time.Time, page string) {
		t.Helper()
		requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
			UPDATE search_console_v2_facts SET page = ?
			WHERE site_id = ? AND date = ? AND dataset = 'pages' AND page <> ?`, page, site.ID, day, landingURL))
	}
	const host = "https://news.example.test"
	for _, page := range []string{
		host + "/./story", host + "/section/../story?src", host + "/%2e/story",
		host + "/a/b/%2E./.%2e/%73tory?sample=%ff", host + "/story/section/%2e%2E",
		"http://www.news.example.test:8080/../../story#other",
	} {
		setAlternate(p.To, page)
		if _, err := store.GetSearchConsoleLandings(ctx, site, mapping, p); !errors.Is(err, ErrSearchConsoleLandingUnavailable) {
			t.Fatalf("expected an ambiguous current page: %v", err)
		}
	}
	for _, page := range []string{
		"https://other.example.test/./story", host + "/story/../other", host + "/section/./story",
		host + "/section//../story", host + "/./Story", host + "/%252e/story", host + "/other?x=/../story",
		host + "/other#/../story", host + "/story//.",
	} {
		setAlternate(p.To, page)
		got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
		if err != nil || got.Current.Sessions != 1 || got.Previous == nil || got.Previous.Sessions != 1 {
			t.Fatalf("unrelated saved path affected either period: %v", err)
		}
	}
	setAlternate(p.From.AddDate(0, 0, -1), host+"/section/%2E./story")
	got, err := store.GetSearchConsoleLandings(ctx, site, mapping, p)
	if err != nil || got.Current.Sessions != 1 || got.Previous != nil {
		t.Fatalf("ambiguous previous path should suppress only the comparison: %+v %v", got, err)
	}
}
