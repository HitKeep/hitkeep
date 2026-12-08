package sites

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"hitkeep/api"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func TestBreakdownRequest(t *testing.T) {
	h, store, userID := setupTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	site, err := store.CreateSite(ctx, userID, "breakdown.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/Start", "/Store", "/Else"} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Path: path, Timestamp: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	goal := &api.Goal{SiteID: site.ID, Name: "Store", Type: "path", Value: "/Store"}
	if err := store.CreateGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query         string
		status, total int
		name          string
	}{
		{"dimension=page&search=st&limit=1&offset=1", 200, 2, "/Store"},
		{"dimension=landing&goal_id=" + goal.ID.String() + "&filter=path:/Store", 200, 1, "/Store"},
		{"dimension=landing&goal_id=" + goal.ID.String() + "&filter=path:/Start", 200, 0, ""},
		{"dimension=exit&funnel_id=" + uuid.NewString(), 200, 0, ""},
		{"dimension=page&offset=-1", 400, 0, ""},
		{"dimension=page&limit=501", 400, 0, ""},
		{"dimension=channel&filter=channel:direct&goal_id=" + goal.ID.String(), 200, 1, "direct"},
		{"dimension=channel&filter=channel:typo", 400, 0, ""},
		{"dimension=invalid", 400, 0, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID.String()+"/breakdown?"+tc.query, nil)
		req.SetPathValue("id", site.ID.String())
		req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
		w := httptest.NewRecorder()
		h.handleGetSiteStatsReport(true).ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body.String())
		}
		if w.Code != 200 {
			continue
		}
		var page api.DimensionBreakdownPage
		if err := json.UnmarshalRead(w.Body, &page); err != nil {
			t.Fatal(err)
		}
		if page.Total != tc.total || (tc.name == "" && len(page.Items) != 0) || (tc.name != "" && (len(page.Items) != 1 || page.Items[0].Name != tc.name)) {
			t.Fatalf("%s: %+v", tc.query, page)
		}
	}
}
