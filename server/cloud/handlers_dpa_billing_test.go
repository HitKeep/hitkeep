//go:build billing

package cloud

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	stdUUID "uuid"

	"github.com/google/uuid"
	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/jsonapi"
)

func writeDPATestTemplate(t *testing.T, path, region, jurisdiction string) {
	t.Helper()
	terms := dpaTerms{
		ProcessorName: "Example Processor", ProcessorDetails: "Example registration and address",
		Intro: "Test introduction", Clauses: [][2]string{{"Scope", "Test clause"}},
		Annexes: []dpaSection{{Title: "Test annex", Rows: [][2]string{{"Region", region}}}},
	}
	data, err := jsonapi.Marshal(dpaTemplate{Version: "2.1", EditionDate: "2026-01-01", Region: region, Jurisdiction: jurisdiction, Terms: map[string]dpaTerms{"de": terms, "en": terms}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDPAWorkflow(t *testing.T) {
	h, store := setupCloudTestHandler(t)
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()
	templatePath := filepath.Join(t.TempDir(), "agreement.json")
	h.ctx.Config.CloudDPAFile = templatePath
	h.ctx.Config.CloudRegion = "eu-central-1"
	team, err := store.CreateManagedCloudAccount(ctx, database.CreateManagedCloudAccountInput{Email: "marta@example.test", GivenName: "Marta", LastName: "Müller", HashedPassword: "hash", TeamName: "Studio"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.registerDPA(mux)
	actor := uuid.Nil
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if actor != uuid.Nil {
			token, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, actor)
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %.200s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	const route = "/api/cloud/dpa"
	const pdf = route + "/pdf"
	const body = `{"company_name":"Atelier Weiß","street":"Grüne Straße 8","postal_code":"10115","city":"Berlin","country":"Deutschland","contact_name":"René","language":"de","accepted":true}`
	request("GET", route, "", 401)
	actor = team.UserID
	w := request("GET", route, "", 200)
	var state struct {
		Eligible     bool                   `json:"eligible"`
		RequiredPlan string                 `json:"required_plan"`
		Current      string                 `json:"current_version"`
		Revision     string                 `json:"revision"`
		Agreement    *database.DPAAgreement `json:"agreement"`
	}
	if err := jsonapi.Unmarshal(w.Body.Bytes(), &state); err != nil || state.Eligible || state.Agreement != nil || state.RequiredPlan != "pro" || state.Revision != "" {
		t.Fatal(w.Body.String(), err)
	}
	for _, w := range []*httptest.ResponseRecorder{request("POST", route, body, 403), request("GET", pdf, "", 403)} {
		if !strings.Contains(w.Body.String(), `"error":"paid_plan_required"`) {
			t.Fatal(w.Body.String())
		}
	}
	for i, plan := range []string{"pro", "business"} {
		if err := store.UpsertCloudBillingAccount(ctx, database.CloudBillingAccount{TenantID: team.TenantID, PlanCode: plan, SubscriptionStatus: "active"}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			request("POST", route, body, 503)
		} else {
			h.ctx.Config.CloudJurisdiction = "US"
			h.ctx.Config.CloudRegion = "us-east-1"
			request("POST", route, body, 503)
		}
		writeDPATestTemplate(t, templatePath, h.ctx.Config.CloudRegion, h.ctx.Config.CloudJurisdiction)
		preview := request("GET", route, "", 200)
		if err := jsonapi.Unmarshal(preview.Body.Bytes(), &state); err != nil || state.Revision == "" || !strings.Contains(preview.Body.String(), "Example Processor") {
			t.Fatal("missing configured terms", err)
		}
		payload := strings.TrimSuffix(body, "}") + `,"version":"` + state.Current + `","revision":"` + state.Revision + `"}`
		if i == 0 {
			request("POST", route, body, 409)
			request("POST", route, strings.Replace(payload, state.Revision, "previous-revision", 1), 409)
			request("GET", pdf, "", 404)
			request("POST", route, strings.Replace(body, "true", "false", 1), 400)
			request("POST", route, strings.Replace(body, `"de"`, `"it"`, 1), 400)
			request("POST", route, strings.Replace(body, "Berlin", " ", 1), 400)
			request("POST", route, strings.Replace(payload, "Berlin", "🏙", 1), 422)
			request("POST", route+"?team_id="+uuid.NewString(), body, 409)
		} else {
			payload = strings.ReplaceAll(strings.ReplaceAll(payload, `"de"`, `"en"`), "Atelier Weiß", "Atelier West")
		}
		var saved database.DPAAgreement
		if err := jsonapi.Unmarshal(request("POST", route, payload, 200).Body.Bytes(), &saved); err != nil {
			t.Fatal(err)
		}
		if saved.ID == stdUUID.Nil() || saved.AcceptedByUserID != stdUUID.UUID(actor) || saved.AcceptedByName != "Marta Müller" || saved.ContactEmail != "marta@example.test" {
			t.Fatalf("acceptance metadata: %+v", saved)
		}
		if err := jsonapi.Unmarshal(request("GET", route, "", 200).Body.Bytes(), &state); err != nil || state.Agreement == nil || state.Agreement.ID != saved.ID || state.Agreement.CompanyName != saved.CompanyName {
			t.Fatalf("reload: %+v %v", state, err)
		}
		w = request("GET", pdf+"?id="+saved.ID.String(), "", 200)
		wantName := "hitkeep-dpa-"
		if saved.Language == "de" {
			wantName = "hitkeep-av-vertrag-"
		}
		if !strings.Contains(w.Header().Get("Content-Disposition"), wantName+saved.AcceptedAt.Format("2006-01-02")+".pdf") {
			t.Fatal("incorrect attachment name")
		}
		if !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF-")) || w.Body.Len() < 5000 || bytes.Count(w.Body.Bytes(), []byte("/Type /Page\n")) < 4 || w.Header().Get("Content-Type") != "application/pdf" || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("invalid PDF response")
		}
		if err := os.WriteFile(templatePath, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		request("POST", route, payload, 503)
		if !bytes.Equal(w.Body.Bytes(), request("GET", pdf, "", 200).Body.Bytes()) {
			t.Fatal("saved PDF changed across downloads")
		}
		request("GET", pdf+"?id="+uuid.NewString(), "", 404)
	}
	member, err := store.CreateUser(ctx, "member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AddTeamMember(ctx, team.TenantID, member, database.TenantRoleMember, actor); err != nil {
		t.Fatal(err)
	}
	if err = store.SetActiveTenantID(ctx, member, team.TenantID); err != nil {
		t.Fatal(err)
	}
	actor = member
	request("GET", route, "", 403)
	request("POST", route, body, 403)
	request("GET", pdf, "", 403)
	actor = team.UserID
	if err = store.UpsertCloudBillingAccount(ctx, database.CloudBillingAccount{TenantID: team.TenantID, PlanCode: "business", SubscriptionStatus: "canceled"}); err != nil {
		t.Fatal(err)
	}
	request("GET", pdf, "", 403)
	if err := store.UpdateInstanceRole(ctx, actor, auth.InstanceAdmin, actor); err != nil {
		t.Fatal(err)
	}
	request("GET", pdf, "", 200)
	h.ctx.Config.CloudHosted = false
	mux = http.NewServeMux()
	h.registerDPA(mux)
	if _, pattern := mux.Handler(httptest.NewRequest("GET", route, nil)); pattern != "" {
		t.Fatal("registered on self-hosted")
	}
}
