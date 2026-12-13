package ingest_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/ingest"
	json "hitkeep/jsonapi"
	serveringest "hitkeep/server/ingest"
	"hitkeep/server/shared"
	"hitkeep/server/sites"
	"hitkeep/testutil/testdb"
)

type trackerProducer struct {
	count int
	topic string
	body  []byte
}

func (p *trackerProducer) Publish(topic string, body []byte) error {
	p.count++
	p.topic, p.body = topic, bytes.Clone(body)
	return nil
}

func (*trackerProducer) Ping() error { return nil }

func TestTrackerMetadataFromHTTPThroughQueueToStatus(t *testing.T) {
	ctx := t.Context()
	store := testdb.Shared(t)
	manager := database.NewTenantStoreManager(store, t.TempDir(), database.WithTenantDataPlane(false))
	t.Cleanup(func() { _ = manager.Close() })
	user, err := store.CreateUser(ctx, "tracker@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateAPIClient(ctx, user, "Tracker test", "test", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteOwner}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSiteTrafficExclusion(ctx, site.ID, database.TrafficExclusionValues{Type: "user_agent", UserAgent: "excluded-bot"}, user); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	filter := blocking.NewIPFilter(store, logger)
	if err := filter.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	producer := &trackerProducer{}
	app := &shared.Context{
		Store:          store,
		TenantStores:   manager,
		Config:         &config.Config{},
		SystemCounters: &database.SystemCounter{},
		Producer:       producer,
		IPFilter:       filter,
	}
	mux := http.NewServeMux()
	serveringest.Register(mux, app)
	sites.Register(mux, app)
	consumer := ingest.NewConsumer(manager, logger, slog.LevelWarn, nil)
	t.Cleanup(consumer.Stop)

	post := func(path, body string, proxy, hints bool) {
		t.Helper()
		*producer = trackerProducer{}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.42:80"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0")
		if proxy {
			req.RemoteAddr = "192.0.2.1:80"
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-HitKeep-Visitor-IP", "192.0.2.42")
		} else if path == "/api/ingest/server/pageview" {
			req.Header.Set("X-API-Key", token)
		}
		if hints {
			req.Header.Set("Sec-Ch-Ua-Mobile", "?1")
			req.Header.Set("Sec-Ch-Ua-Platform", `"Android"`)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST %s returned %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	var sequence byte
	deliver := func(topic, source, version string) {
		t.Helper()
		if producer.count != 1 || producer.topic != topic {
			t.Fatalf("expected one %s message, got %d on %q", topic, producer.count, producer.topic)
		}
		sequence++
		if err := consumer.DeliverForTest(producer.topic, sequence, producer.body); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID.String()+"/tracking/status", nil)
		req.Header.Set("X-API-Key", token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var status api.SiteTrackingStatus
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &status) != nil {
			t.Fatalf("tracking status returned %d: %s", rec.Code, rec.Body.String())
		}
		if status.SiteID != site.ID || status.Status != api.TrackingStatusLive || status.TrackerSource != source || status.TrackerVersion != version {
			t.Fatalf("after message %d expected live tracker (%q, %q), got %+v", sequence, source, version, status)
		}
		if (source == "" && bytes.Contains(rec.Body.Bytes(), []byte(`"tracker_source"`))) ||
			(version == "" && bytes.Contains(rec.Body.Bytes(), []byte(`"tracker_version"`))) {
			t.Fatal("status should omit unknown tracker fields")
		}
	}

	var direct api.Hit
	for _, tc := range []struct {
		proxy, hints bool
		device       string
	}{
		{false, true, "Mobile"}, {true, true, "Mobile"},
		{false, false, "Desktop"}, {true, false, "Desktop"},
	} {
		post("/ingest", `{"path":"/","tsrc":" custom ","tv":" 1.2 "}`, tc.proxy, tc.hints)
		deliver("hits", "custom", "1.2")
		var hit api.Hit
		if err := json.Unmarshal(producer.body, &hit); err != nil || hit.SiteID != site.ID || hit.SessionID == uuid.Nil || hit.DeviceType == nil || *hit.DeviceType != tc.device {
			t.Fatalf("unexpected hit for %+v: %+v, err %v", tc, hit, err)
		}
		if !tc.proxy {
			direct = hit
		} else if hit.Timestamp.Truncate(24*time.Hour).Equal(direct.Timestamp.Truncate(24*time.Hour)) && hit.SessionID != direct.SessionID {
			t.Fatal("authenticated proxy lost direct session")
		}
	}
	analytics, err := app.AnalyticsStore(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	var mobile, desktop int
	if err := analytics.DB().QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE device_type = 'Mobile'), count(*) FILTER (WHERE device_type = 'Desktop')
		FROM hits WHERE site_id = ?
	`, site.ID).Scan(&mobile, &desktop); err != nil || mobile != 2 || desktop != 2 {
		t.Fatalf("stored mobile=%d desktop=%d, err %v", mobile, desktop, err)
	}
	post("/ingest", `{"path":"/","ua":"excluded-bot","tsrc":"ignored"}`, true, true)
	if producer.count != 0 || app.SystemCounters.Rejections.Load() != 1 {
		t.Fatal("expected the configured bot exclusion to suppress publication")
	}
	post("/ingest/event", `{"n":"click","tsrc":"@hitkeep/tracker","tv":"2.1.0"}`, true, false)
	deliver("events", "@hitkeep/tracker", "2.1.0")
	post("/ingest", `{"path":"/","tsrc":"hk.js"}`, false, false)
	deliver("hits", "hk.js", "")
	post("/ingest/event", `{"n":"click","tv":"3"}`, false, false)
	deliver("events", "", "3")

	// Server ingestion has no tracker fields. Its legacy-shaped message must
	// replace both fields with unknown, even if a caller sends browser keys.
	post("/api/ingest/server/pageview", `{
		"url":"https://example.com/server","visitor_ip":"192.0.2.42","user_agent":"Browser",
		"timestamp":"`+time.Now().UTC().Format(time.RFC3339Nano)+`","tsrc":"ignored","tv":"ignored"
	}`, false, false)
	if bytes.Contains(producer.body, []byte("tracker_")) {
		t.Fatal("server hit acquired tracker fields")
	}
	deliver("hits", "", "")
}
