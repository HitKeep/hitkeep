package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandleGetSystemReport(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.JWTSecret = "report-secret-must-not-leak"
	h.ctx.BackupStatus.SetConfig(true, "private-target", 15, 4)
	h.ctx.SystemCounters.Spam.Store(7)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/report", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetSystemReport().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
		t.Fatalf("expected text/markdown content type, got %q", ct)
	}

	report := w.Body.String()
	for _, section := range []string{
		"# HitKeep System Report",
		"## Instance",
		"## Configuration",
		"## Storage",
		"## DuckDB Memory",
		"## Ingest (24h)",
		"## Ingest since process start\n\n- Rejections: 0\n- Spam drops: 7",
		"## Backups\n\n- Snapshot freshness: unknown",
		"## Features",
	} {
		if !strings.Contains(report, section) {
			t.Fatalf("expected report to contain %q\nreport:\n%s", section, report)
		}
	}
	if !strings.Contains(report, "Go version") {
		t.Fatal("expected report to include the Go runtime version")
	}
	if strings.Contains(report, "report-secret-must-not-leak") || strings.Contains(report, "private-target") {
		t.Fatal("report must not leak secrets or backup destinations")
	}
}

func TestSystemReportDistinguishesBackupFailureAndRecovery(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	status := h.ctx.BackupStatus
	status.SetConfig(true, "private-target", 15, 4)
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	if err := status.SetLastBackup(at); err != nil {
		t.Fatal(err)
	}
	status.SetFailed(at.Add(time.Second), "private-provider-response")
	check := func(latest string) {
		t.Helper()
		req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/report", nil), ownerID)
		w := httptest.NewRecorder()
		h.handleGetSystemReport().ServeHTTP(w, req)
		report := w.Body.String()
		if w.Code != http.StatusOK || strings.Contains(report, "private-provider-response") || strings.Contains(report, "private-target") {
			t.Fatal("unexpected report status or exposed backup details")
		}
		for _, line := range []string{
			"Snapshot freshness: current",
			"Last failed backup attempt: " + at.Add(time.Second).Format(time.RFC3339),
			"Latest backup attempt: " + latest,
			"Failed attempts since process start: 1",
		} {
			if !strings.Contains(report, line) {
				t.Fatalf("missing backup line %q", line)
			}
		}
	}
	check("failed")
	if err := status.SetLastBackup(at.Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	check("completed")
}
