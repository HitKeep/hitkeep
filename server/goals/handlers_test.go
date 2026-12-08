package goals

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/config"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
	"hitkeep/webhooks"
)

type recordingWebhookEmitter struct {
	events []webhooks.Event
	err    error
}

func (e *recordingWebhookEmitter) Emit(_ context.Context, event webhooks.Event) (webhooks.Emission, error) {
	e.events = append(e.events, event)
	return webhooks.Emission{EventID: uuid.New()}, e.err
}

func setupTenantGoalsTestEnv(t *testing.T) (*handler, *database.Store, *database.Store, uuid.UUID) {
	t.Helper()

	ctx := t.Context()
	basePath := t.TempDir()
	store := testdb.SharedAt(t, filepath.Join(basePath, "hitkeep.db"))

	tenantMgr := database.NewTenantStoreManager(store, basePath)

	t.Cleanup(func() {
		_ = tenantMgr.Close()
		_ = store.Close()
	})

	userID, err := store.CreateUser(ctx, "team-owner@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	team, err := store.CreateTenant(ctx, userID, "Acme Analytics", "")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if err := store.SetActiveTenantID(ctx, userID, team.ID); err != nil {
		t.Fatalf("set active tenant: %v", err)
	}

	site, err := store.CreateSite(ctx, userID, "acme-analytics.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	tenantStore, err := tenantMgr.ForTenant(ctx, team.ID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}

	h := &handler{
		ctx: &shared.Context{
			Store:        store,
			TenantStores: tenantMgr,
			Config:       &config.Config{},
		},
	}

	return h, store, tenantStore, site.ID
}

func TestHandleGoalCRUDUsesTenantAnalyticsStore(t *testing.T) {
	h, sharedStore, tenantStore, siteID := setupTenantGoalsTestEnv(t)
	ctx := t.Context()
	emitter := &recordingWebhookEmitter{err: errors.New("webhook storage unavailable")}
	h.ctx.Webhooks = emitter

	body, err := json.Marshal(api.Goal{
		Name:  "Signup",
		Type:  "event",
		Value: "signup_completed",
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	createReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/sites/"+siteID.String()+"/goals", bytes.NewReader(body))
	createReq.SetPathValue("id", siteID.String())
	createResp := httptest.NewRecorder()
	h.handleCreateGoal().ServeHTTP(createResp, createReq)

	if createResp.Code != http.StatusCreated {
		t.Fatalf("expected create status %d, got %d: %s", http.StatusCreated, createResp.Code, createResp.Body.String())
	}
	if len(emitter.events) != 1 || emitter.events[0].Type != webhooks.EventGoalCreated || emitter.events[0].SiteID == nil || *emitter.events[0].SiteID != siteID {
		t.Fatalf("expected non-blocking goal.created event, got %+v", emitter.events)
	}

	sharedGoals, err := sharedStore.GetGoals(ctx, siteID)
	if err != nil {
		t.Fatalf("shared GetGoals: %v", err)
	}
	if len(sharedGoals) != 0 {
		t.Fatalf("analytics writes must not reach the control store, got %d shared goals", len(sharedGoals))
	}

	tenantGoals, err := tenantStore.GetGoals(ctx, siteID)
	if err != nil {
		t.Fatalf("tenant GetGoals: %v", err)
	}
	if len(tenantGoals) != 1 {
		t.Fatalf("expected 1 goal in tenant store, got %d", len(tenantGoals))
	}

	getReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/sites/"+siteID.String()+"/goals", nil)
	getReq.SetPathValue("id", siteID.String())
	getResp := httptest.NewRecorder()
	h.handleGetGoals().ServeHTTP(getResp, getReq)

	if getResp.Code != http.StatusOK {
		t.Fatalf("expected get status %d, got %d: %s", http.StatusOK, getResp.Code, getResp.Body.String())
	}

	var gotGoals []api.Goal
	if err := json.UnmarshalRead(getResp.Body, &gotGoals); err != nil {
		t.Fatalf("decode goals response: %v", err)
	}
	if len(gotGoals) != 1 || gotGoals[0].Name != "Signup" {
		t.Fatalf("expected tenant goal in response, got %+v", gotGoals)
	}

	updateBody, _ := json.Marshal(api.Goal{Name: "Activated", Type: "event", Value: "account_activated"})
	updateReq := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/sites/"+siteID.String()+"/goals/"+gotGoals[0].ID.String(), bytes.NewReader(updateBody))
	updateReq.SetPathValue("id", siteID.String())
	updateReq.SetPathValue("goalID", gotGoals[0].ID.String())
	updateResp := httptest.NewRecorder()
	h.handleUpdateGoal().ServeHTTP(updateResp, updateReq)
	if updateResp.Code != http.StatusOK {
		t.Fatalf("expected update status %d, got %d: %s", http.StatusOK, updateResp.Code, updateResp.Body.String())
	}
	var updatedGoal api.Goal
	if err := json.UnmarshalRead(updateResp.Body, &updatedGoal); err != nil {
		t.Fatalf("decode updated goal: %v", err)
	}
	if updatedGoal.ID != gotGoals[0].ID || !updatedGoal.CreatedAt.Equal(gotGoals[0].CreatedAt) || updatedGoal.Value != "account_activated" {
		t.Fatalf("expected stable goal identity and updated definition, got %+v", updatedGoal)
	}
	if len(emitter.events) != 2 || emitter.events[1].Type != webhooks.EventGoalUpdated {
		t.Fatalf("expected non-blocking goal.updated event, got %+v", emitter.events)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/sites/"+siteID.String()+"/goals/"+tenantGoals[0].ID.String(), nil)
	deleteReq.SetPathValue("id", siteID.String())
	deleteReq.SetPathValue("goalID", tenantGoals[0].ID.String())
	deleteResp := httptest.NewRecorder()
	h.handleDeleteGoal().ServeHTTP(deleteResp, deleteReq)

	if deleteResp.Code != http.StatusOK {
		t.Fatalf("expected delete status %d, got %d: %s", http.StatusOK, deleteResp.Code, deleteResp.Body.String())
	}
	if len(emitter.events) != 3 || emitter.events[2].Type != webhooks.EventGoalDeleted {
		t.Fatalf("expected non-blocking goal.deleted event, got %+v", emitter.events)
	}

	tenantGoals, err = tenantStore.GetGoals(ctx, siteID)
	if err != nil {
		t.Fatalf("tenant GetGoals after delete: %v", err)
	}
	if len(tenantGoals) != 0 {
		t.Fatalf("expected tenant goal to be deleted, got %d remaining", len(tenantGoals))
	}

	sharedGoals, err = sharedStore.GetGoals(ctx, siteID)
	if err != nil {
		t.Fatalf("shared GetGoals after delete: %v", err)
	}
	if len(sharedGoals) != 0 {
		t.Fatalf("analytics delete must not touch the control store, got %d remaining", len(sharedGoals))
	}
}

func TestHandleGetFunnelsUsesTenantAnalyticsStore(t *testing.T) {
	h, sharedStore, tenantStore, siteID := setupTenantGoalsTestEnv(t)
	ctx := t.Context()

	err := tenantStore.CreateFunnel(ctx, &api.Funnel{
		SiteID: siteID,
		Name:   "Checkout Funnel",
		Steps: []api.FunnelStep{
			{Type: "path", Value: "/pricing"},
			{Type: "event", Value: "signup_completed"},
		},
	})
	if err != nil {
		t.Fatalf("create funnel in tenant store: %v", err)
	}

	sharedFunnels, err := sharedStore.GetFunnels(ctx, siteID)
	if err != nil {
		t.Fatalf("shared GetFunnels: %v", err)
	}
	if len(sharedFunnels) != 0 {
		t.Fatalf("expected no funnels in shared store, got %d", len(sharedFunnels))
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/funnels", nil)
	getReq.SetPathValue("id", siteID.String())
	getResp := httptest.NewRecorder()
	h.handleGetFunnels().ServeHTTP(getResp, getReq)

	if getResp.Code != http.StatusOK {
		t.Fatalf("expected get status %d, got %d: %s", http.StatusOK, getResp.Code, getResp.Body.String())
	}

	var gotFunnels []api.Funnel
	if err := json.UnmarshalRead(getResp.Body, &gotFunnels); err != nil {
		t.Fatalf("decode funnels response: %v", err)
	}
	if len(gotFunnels) != 1 || gotFunnels[0].Name != "Checkout Funnel" {
		t.Fatalf("expected tenant funnel in response, got %+v", gotFunnels)
	}
}

func TestHandleUpdateFunnelPreservesIdentityAndReturnsNotFound(t *testing.T) {
	h, _, tenantStore, siteID := setupTenantGoalsTestEnv(t)
	ctx := t.Context()
	funnel := api.Funnel{
		SiteID: siteID,
		Name:   "Checkout",
		Steps: []api.FunnelStep{
			{Type: "path", Value: "/cart"},
			{Type: "event", Value: "purchase"},
		},
	}
	if err := tenantStore.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatalf("create funnel: %v", err)
	}
	storedFunnels, err := tenantStore.GetFunnels(ctx, siteID)
	if err != nil {
		t.Fatalf("get created funnel: %v", err)
	}
	if len(storedFunnels) != 1 {
		t.Fatalf("expected one stored funnel, got %d", len(storedFunnels))
	}
	persistedCreatedAt := storedFunnels[0].CreatedAt

	body, _ := json.Marshal(api.Funnel{
		Name: "Updated checkout",
		Steps: []api.FunnelStep{
			{Type: "event", Value: "begin_checkout"},
			{Type: "event", Value: "purchase"},
		},
	})
	req := httptest.NewRequest(http.MethodPut, "/api/sites/"+siteID.String()+"/funnels/"+funnel.ID.String(), bytes.NewReader(body))
	req.SetPathValue("id", siteID.String())
	req.SetPathValue("funnelID", funnel.ID.String())
	resp := httptest.NewRecorder()
	h.handleUpdateFunnel().ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected update status %d, got %d: %s", http.StatusOK, resp.Code, resp.Body.String())
	}
	var updated api.Funnel
	if err := json.UnmarshalRead(resp.Body, &updated); err != nil {
		t.Fatalf("decode updated funnel: %v", err)
	}
	if updated.ID != funnel.ID || !updated.CreatedAt.Equal(persistedCreatedAt) || updated.Name != "Updated checkout" || updated.Steps[0].Type != "event" {
		t.Fatalf("expected stable funnel identity and updated definition, got %+v", updated)
	}

	missingID := uuid.New()
	missingReq := httptest.NewRequest(http.MethodPut, "/api/sites/"+siteID.String()+"/funnels/"+missingID.String(), bytes.NewReader(body))
	missingReq.SetPathValue("id", siteID.String())
	missingReq.SetPathValue("funnelID", missingID.String())
	missingResp := httptest.NewRecorder()
	h.handleUpdateFunnel().ServeHTTP(missingResp, missingReq)
	if missingResp.Code != http.StatusNotFound {
		t.Fatalf("expected missing update status %d, got %d", http.StatusNotFound, missingResp.Code)
	}
}

func TestHandleGetFunnelStats(t *testing.T) {
	h, _, store, siteID := setupTenantGoalsTestEnv(t)
	funnel := api.Funnel{SiteID: siteID, Name: "Checkout", Steps: []api.FunnelStep{
		{Type: "path", Value: "/cart"}, {Type: "path", Value: "/done"},
	}}
	if err := store.CreateFunnel(t.Context(), &funnel); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	for i, device := range []string{"Mobile", "Mobile", "Mobile", "Desktop", "Desktop", "Tablet"} {
		session := uuid.New()
		landing := "/home"
		if i == 0 {
			landing = "/pricing"
		}
		for step, path := range []string{landing, "/cart", "/done"} {
			if err := store.Exec(t.Context(), "INSERT INTO hits(site_id, session_id, page_id, timestamp, path, device_type) VALUES(?,?,uuid(),?,?,?)", siteID, session, start.Add(time.Duration(step)*time.Second), path, device); err != nil {
				t.Fatal(err)
			}
		}
	}
	request := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?"+query, nil)
		req.SetPathValue("id", siteID.String())
		req.SetPathValue("funnelID", funnel.ID.String())
		resp := httptest.NewRecorder()
		h.handleGetFunnelStats()(resp, req)
		return resp
	}
	for _, tc := range []struct {
		query   string
		entries int
	}{
		{"", 6}, {"filter=device:Mobile", 3}, {"filter=landing:/pricing", 1},
		{"breakdown=device&breakdown_limit=2", 6},
	} {
		t.Run(tc.query, func(t *testing.T) {
			resp := request(tc.query)
			if resp.Code != http.StatusOK {
				t.Fatalf("status %d: %s", resp.Code, resp.Body)
			}
			var got api.FunnelStats
			if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.TotalEntries != tc.entries || got.TotalCompletions != tc.entries || len(got.Steps) != 2 {
				t.Fatalf("unexpected counts: %+v", got)
			}
			for _, median := range []*float64{got.OverallMedianSeconds, got.Steps[0].MedianDwellSeconds, got.Steps[1].MedianSecondsFromPrevious} {
				if median == nil || *median != 1 {
					t.Fatalf("expected one second timing: %s", resp.Body)
				}
			}
			if tc.query != "breakdown=device&breakdown_limit=2" {
				if bytes.Contains(resp.Body.Bytes(), []byte(`"breakdown"`)) {
					t.Fatalf("unexpected breakdown: %s", resp.Body)
				}
				return
			}
			b := got.Breakdown
			if b == nil || b.Dimension != "device" || b.Limit != 2 || len(b.Segments) != 3 {
				t.Fatalf("unexpected breakdown: %+v", b)
			}
			for i, value := range []string{"Mobile", "Desktop", ""} {
				s := b.Segments[i]
				if s.Value != value || s.TotalEntries != 3-i || s.IsOther != (i == 2) {
					t.Errorf("segment %d: %+v", i, s)
				}
			}
		})
	}
	for _, query := range []string{"breakdown=invalid", "breakdown_limit=0", "breakdown_limit=x", "filter=bad", "cohort_goal_id=bad", "funnel_id=bad"} {
		if resp := request(query); resp.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, body %s", query, resp.Code, resp.Body)
		}
	}
	funnel.ID = uuid.New()
	if resp := request(""); resp.Code != http.StatusNotFound {
		t.Fatalf("missing funnel: status %d, body %s", resp.Code, resp.Body)
	}
}

func TestTimeseriesFilterContract(t *testing.T) {
	h, _, _, siteID := setupTenantGoalsTestEnv(t)
	selector := uuid.New()
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"filter=path%5Bcontains%5D%3A%2FCity%2F&filter=path%5Bnot_contains%5D%3Apreview", http.StatusOK},
		{"filter=device%5Bcontains%5D%3Aphone", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodGet, "/timeseries?goal_id="+selector.String()+"&"+tc.query, nil)
		req.SetPathValue("id", siteID.String())

		w := httptest.NewRecorder()
		h.handleTimeseries("goal_id", "Invalid goal_id", "timeseries", func(_ context.Context, _ *database.Store, params api.AnalyticsParams, ids []uuid.UUID) (any, error) {
			if tc.status != http.StatusOK || params.SiteID != siteID || len(ids) != 1 || ids[0] != selector || len(params.Filters) != 2 || params.Filters[0] != (api.Filter{Type: "path", Operator: api.FilterContains, Value: "/City/"}) || params.Filters[1].Operator != api.FilterNotContains {
				t.Fatalf("unexpected scope %+v ids %v", params, ids)
			}
			return []api.GoalSeriesPoint{}, nil
		}).ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("status %d: %s", w.Code, w.Body.String())
		}
	}
}
