package sites

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

type migrationFixture struct {
	m           *migrations
	team, actor uuid.UUID
}

func newMigrationTest(t *testing.T) *migrationFixture {
	t.Helper()
	h, s, actor := setupTestEnv(t)
	h.ctx.Config.DataPath = t.TempDir()
	team, err := s.GetActiveTenantID(t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	f := &migrationFixture{newMigrations(t.Context(), h.ctx), team, actor}
	t.Cleanup(func() { f.m.wg.Wait() })
	return f
}

func (f *migrationFixture) request(t *testing.T, method, suffix string, body []byte, code int) *httptest.ResponseRecorder {
	t.Helper()
	base := "/api/user/teams/" + f.team.String() + "/migrations"
	r := httptest.NewRequestWithContext(context.WithValue(t.Context(), shared.UserIDKey, f.actor), method, base+suffix, bytes.NewReader(body))
	r.SetPathValue("id", f.team.String())
	if suffix != "" {
		r.SetPathValue("jobID", strings.Split(strings.TrimPrefix(suffix, "/"), "/")[0])
	}
	w := httptest.NewRecorder()
	f.m.serve(w, r)
	if w.Code != code {
		t.Fatalf("%s %s: got %d, want %d: %.110s", method, suffix, w.Code, code, w.Body.String())
	}
	return w
}
func (f *migrationFixture) job(t *testing.T, suffix, body string, code int, want string) migrationJob {
	t.Helper()
	var job migrationJob
	resp := f.request(t, "POST", suffix, []byte(body), code)
	if err := json.Unmarshal(resp.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	f.m.wg.Wait()
	resp = f.request(t, "GET", "/"+job.ID.String(), nil, http.StatusOK)
	if err := json.Unmarshal(resp.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.Status != want {
		t.Fatalf("got %s, want %s", job.Status, want)
	}
	return job
}

func TestMigrationRetryStatus(t *testing.T) {
	sites := []migrationSite{{Status: "completed"}, {Status: "failed"}, {Status: "failed"}, {Status: "exists"}}
	sites[1].Status = "completed"
	if importResult(sites, false) != "partial" {
		t.Fatal("successful retry hid a failed site")
	}
	sites[2].Status = "completed"
	if importResult(sites, false) != "completed" {
		t.Fatal("pre-existing domain blocked completion")
	}
}

func TestMigrationHTTPRoundTrip(t *testing.T) {
	from, to := newMigrationTest(t), newMigrationTest(t)
	for _, invalid := range []string{`{"direction":"import","size_bytes":0}`, `{"direction":"import","size_bytes":1,"site_ids":[]}`, `{"direction":"import","size_bytes":1,"site_ids":null}`, `{"direction":"export","site_ids":[]}`} {
		to.request(t, "POST", "", []byte(invalid), 400)
	}
	site, err := from.m.ctx.Store.CreateSite(t.Context(), from.actor, "portable.example.com")
	if err != nil {
		t.Fatal(err)
	}
	from.request(t, "POST", "", fmt.Appendf(nil, `{"direction":"export","site_ids":["%s"],"size_bytes":null}`, site.ID), 400)
	export := from.job(t, "", fmt.Sprintf(`{"direction":"export","site_ids":["%s"]}`, site.ID), 202, "ready")
	download := "/" + export.ID.String() + "/download"
	resp := from.request(t, "GET", download, nil, 200)
	if resp.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("cacheable migration")
	}
	file := resp.Body.Bytes()
	upload := to.job(t, "", fmt.Sprintf(`{"direction":"import","size_bytes":%d}`, len(file)), 201, "uploading")
	path := "/" + upload.ID.String()
	chunk := path + "/chunks?offset="
	to.request(t, "PUT", chunk+"1", file[:4], 409)
	to.request(t, "PUT", chunk+"0", file[:4], 200)
	to.m = newMigrations(t.Context(), to.m.ctx)
	to.request(t, "PUT", chunk+"0", []byte("xxxx"), 409)
	to.request(t, "PUT", chunk+"0", file[:4], 200)
	to.request(t, "PUT", chunk+"4", file[4:], 200)
	to.request(t, "POST", path+"/validate", []byte(`{"direction":"import"}`), 400)
	to.request(t, "POST", path+"/validate", []byte("null"), 400)
	to.job(t, path+"/validate", "{}", 202, "review")
	to.request(t, "POST", path+"/start", []byte(`{"size_bytes":12}`), 400)
	to.request(t, "POST", path+"/start", []byte(`{"site_ids":[]}`), 400)
	if _, err := os.Stat(to.m.path(upload.ID, archiveName)); !os.IsNotExist(err) {
		t.Fatal("verified job kept the original upload")
	}
	to.m = newMigrations(t.Context(), to.m.ctx)
	selection := fmt.Sprintf(`{"site_ids":["%s"]}`, site.ID)
	imported := to.job(t, path+"/start", selection, 202, "completed")
	if len(imported.Sites) != 1 || imported.Sites[0].NewID == uuid.Nil || imported.Sites[0].NewID == site.ID {
		t.Fatal("no new destination")
	}
	if _, err := os.Stat(to.m.path(upload.ID, stageName)); !os.IsNotExist(err) {
		t.Fatal("completed job kept staged site data")
	}
	to.request(t, "POST", path+"/start", []byte(selection), 409)
	to.request(t, "DELETE", path, nil, 204)
	to.request(t, "GET", path, nil, 404)
	if got, err := to.m.ctx.Store.FindSiteByDomain(t.Context(), site.Domain); err != nil || got == nil {
		t.Fatal("discarding job removed site")
	}
	owner := from.actor
	from.actor = uuid.New()
	from.request(t, "GET", download, nil, 403)
	from.actor = owner
	r := from.m.jobs[export.ID]
	r.Job.ExpiresAt = time.Now().Add(-time.Hour)
	from.m.jobs[export.ID] = r
	from.m.prune()
	from.request(t, "GET", download, nil, 404)
}
