package hitkeepcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/google/uuid"
	"github.com/spf13/afero"
)

func TestImportStartWaitOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, provider, status string
		calls, exit            int
		want                   string
	}{
		{"no wait", "ga4", "queued", 1, 0, "queued"},
		{"success", "ga4", "completed", 3, 0, "completed"},
		{"conflict", "ga4", "failed", 3, 1, "existing GA4 dates"},
		{"validation failure", "ga4", "validation_failed", 3, 1, "failed validation"},
		{"inconsistent result", "ga4", "completed", 3, 1, "Check import status"},
		{"provider failure", "plausible", "failed", 3, 1, "Review import history"},
		{"deleted", "ga4", "deleted", 3, 1, "was deleted"},
		{"unknown", "ga4", "private", 3, 1, "unexpected status"},
		{"interrupted", "ga4", "", 2, 1, "may still be running"},
		{"read error", "ga4", "", 2, 1, "Check import status"},
		{"start error", "ga4", "", 1, 1, "confirm import start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var stdout, stderr bytes.Buffer
				cmd := importCommand{ctx: ctx, out: &stdout, errOut: &stderr}
				opts := importCLIOptions{siteID: "site", importID: uuid.NewString(), wait: tc.name != "no wait"}
				client := newImportAPIClient("https://example.org", "private")
				path := "/api/sites/site/imports/" + opts.importID
				calls := 0
				client.client.Transport = ga4TokenTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					status := tc.status
					detail := ""
					if calls == 1 {
						if req.Method != http.MethodPost || req.URL.Path != path+"/start" {
							t.Fatal("expected start request")
						}
						if tc.name == "start error" {
							return ga4Reply(503, "private"), nil
						}
						status = "queued"
					} else {
						if calls > tc.calls || req.Method != http.MethodGet || req.URL.Path != path {
							t.Fatal("unexpected poll")
						}
						if calls == 2 {
							if tc.name == "read error" {
								return ga4Reply(500, "private"), nil
							}
							if tc.name == "interrupted" {
								cancel()
							}
							status = "running"
						} else if tc.exit != 0 {
							detail = "private"
						}
					}
					return ga4Reply(200, fmt.Sprintf(`{"id":%q,"provider":%q,"status":%q,"error":%q}`,
						opts.importID, tc.provider, status, detail)), nil
				})

				err := cmd.startImport(client, opts)
				if tc.exit == 0 {
					if err != nil || stderr.Len() != 0 || !strings.Contains(stdout.String(), tc.want) {
						t.Fatal("expected successful import status on stdout")
					}
				} else if exit, ok := errors.AsType[*ExitError](err); !ok || exit.Code != tc.exit || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
					t.Fatal("expected nonzero exit and actionable stderr")
				}
				output := stdout.String() + stderr.String()
				if calls != tc.calls || strings.Contains(output, "private") || (calls > 1 && !strings.Contains(output, opts.importID)) {
					t.Fatalf("unexpected requests or unsafe output after %d calls", calls)
				}
			})
		})
	}
}

func TestImportCommandUsesRootConfigurationAndStreams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sites/site/imports" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"imports":[]}`)
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "hitkeep.yaml")
	if err := os.WriteFile(path, []byte("api-url: "+server.URL+"\napi-token: file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	root := NewRootCommand(slog.New(slog.DiscardHandler))
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	if err := ExecuteRoot(t.Context(), root, []string{"--config", path, "import", "list", "--site", "site"}); err != nil {
		t.Fatalf("ExecuteRoot() error = %v", err)
	}
	if got := stdout.String(); got != "" {
		t.Errorf("stdout = %q, want empty", got)
	}
	if got := stderr.String(); got != "" {
		t.Errorf("stderr = %q, want empty", got)
	}
}

func TestImportCommandUsesTypedConfigurationAndFlagOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hitkeep.yaml")
	if err := os.WriteFile(path, []byte("public-url: http://public-file.example\napi-url: http://api-file.example\napi-token: file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HITKEEP_API_URL", "http://api-env.example")
	t.Setenv("HITKEEP_API_TOKEN", "env-token")
	command, err := newImportExecutor(t.Context(), afero.NewOsFs(), nil, io.Discard, io.Discard, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	options, err := command.resolveOptions(importCLIOptions{siteID: "site", apiURL: "http://flag.example", token: "flag-token"})
	if err != nil {
		t.Fatal(err)
	}
	if options.apiURL != "http://flag.example" || options.token != "flag-token" {
		t.Fatalf("flag overrides = (%q, %q), want flag values", options.apiURL, options.token)
	}
}

func TestImportCommandPreservesHelpAndValidationExitSemantics(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{name: "help", args: []string{"list", "--help"}, want: 0},
		{name: "missing token", args: []string{"list", "--site", "site"}, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HITKEEP_API_TOKEN", "")
			var stdout, stderr bytes.Buffer
			command := newImportCommandRoute(afero.NewMemMapFs(), nil)
			command.SetOut(&stdout)
			command.SetErr(&stderr)
			command.SetArgs(tt.args)
			err := command.ExecuteContext(t.Context())
			if tt.want == 0 {
				if err != nil {
					t.Fatalf("ExecuteContext() error = %v", err)
				}
				if got := stdout.String(); !strings.Contains(got, "Usage:\n  import list [flags]\n") {
					t.Errorf("help stdout = %q, want Cobra usage", got)
				}
				if got := stderr.String(); got != "" {
					t.Errorf("help stderr = %q, want empty", got)
				}
				return
			}
			if exitErr, ok := errors.AsType[*ExitError](err); !ok || exitErr.Code != tt.want {
				t.Fatalf("ExecuteContext() error = %v, want ExitError code %d", err, tt.want)
			}
			if got := stdout.String(); got != "" {
				t.Errorf("stdout = %q, want empty", got)
			}
			if got := stderr.String(); got != "--token or HITKEEP_API_TOKEN is required\n" {
				t.Errorf("validation stderr = %q", got)
			}
		})
	}
}
