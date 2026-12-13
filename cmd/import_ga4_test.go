package hitkeepcmd

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/spf13/cobra"

	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
)

func ga4Args() []string {
	return []string{"import", "ga4-preview", "--property", "987654", "--stream", "123456",
		"--host", "example.org", "--time-zone", "UTC", "--from", "2026-04-01", "--to", "2026-04-07"}
}

func TestGA4PreviewRoot(t *testing.T) {
	t.Setenv("HITKEEP_GA4_CREDENTIALS_FILE", "")
	t.Setenv("HITKEEP_API_TOKEN", "private")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "private")
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"help", []string{"import", "ga4-preview", "--help"}, 0, "HITKEEP_GA4_CREDENTIALS_FILE"},
		{"local authorization required", ga4Args(), 1, "HITKEEP_GA4_CREDENTIALS_FILE"},
		{"no server flags", append(ga4Args(), "--token=private"), 2, "Invalid"},
		{"no credential flags", append(ga4Args(), "--credentials=private"), 2, "Invalid"},
		{"repeated source", append(ga4Args(), "--host", "private.example"), 2, "Invalid"},
		{"unexpected argument", append(ga4Args(), "private"), 2, "flags only"},
		{"missing flags", []string{"import", "ga4-preview"}, 2, "numeric"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := NewRootCommand(slog.New(slog.DiscardHandler))
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			err := ExecuteRoot(t.Context(), root, tc.args)
			code := 0
			output := stdout.String() + stderr.String()
			if exit, ok := errors.AsType[*ExitError](err); ok {
				code = exit.Code
			} else if err != nil {
				code = 1
				output += err.Error()
			}
			if code != tc.code || !strings.Contains(output, tc.want) || (code != 0 && (stdout.Len() > 0 || strings.Contains(output, "private"))) {
				t.Fatalf("code %d, output %q", code, output)
			}
			if code == 0 && (strings.Contains(output, "--token") || strings.Contains(output, "--url")) {
				t.Fatal("preview inherited upload flags")
			}
		})
	}
}

func syntheticServiceAccount(t *testing.T) afero.Fs {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "private@example.org",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		"token_uri":    "https://example.org/untrusted",
		"subject":      "private@example.org",
		"scope":        "untrusted",
	})
	if err != nil {
		t.Fatal(err)
	}
	fs := afero.NewMemMapFs()
	if err := afero.WriteFile(fs, "private.json", data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HITKEEP_GA4_CREDENTIALS_FILE", "private.json")
	return fs
}

func ga4Reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func checkGA4Assertion(t *testing.T, req *http.Request) {
	t.Helper()
	if req.Method != "POST" || req.URL.String() != "https://oauth2.googleapis.com/token" || req.Header.Get("Authorization") != "" {
		t.Fatal("unexpected OAuth exchange")
	}
	if err := req.ParseForm(); err != nil {
		t.Fatal("invalid OAuth request")
	}
	parts := strings.Split(req.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Fatal("missing signed service account assertion")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	if err != nil || json.Unmarshal(payload, &claims) != nil ||
		claims["scope"] != "https://www.googleapis.com/auth/analytics.readonly" ||
		claims["aud"] != "https://oauth2.googleapis.com/token" || claims["sub"] != nil {
		t.Fatal("expected the read-only Analytics scope without delegation")
	}
}

func TestGA4PreviewLocalOnly(t *testing.T) {
	fs := syntheticServiceAccount(t)
	t.Setenv("HITKEEP_API_TOKEN", "private-server-token")
	t.Setenv("HITKEEP_API_URL", "https://example.org/private")
	data, err := os.ReadFile("../tests/fixtures/imports/ga4/week.json")
	if err != nil {
		t.Fatal(err)
	}
	var reports map[string]json.RawMessage
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"preview", "export", "partial failure", "redirect", "wrong scope"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			calls := 0
			fake := ga4TokenTransport(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				calls++
				if calls == 1 {
					checkGA4Assertion(t, req)
					switch mode {
					case "redirect":
						resp := ga4Reply(307, "private")
						resp.Header.Set("Location", "https://example.org/untrusted")
						return resp, nil
					case "wrong scope":
						return ga4Reply(200, `{"access_token":"private","scope":"unexpected"}`), nil
					}
					return ga4Reply(200, `{"access_token":"private","token_type":"Bearer","expires_in":3600}`), nil
				}
				if req.URL.Host != "analyticsdata.googleapis.com" || req.Header.Get("Authorization") != "Bearer private" {
					t.Fatal("unexpected API target or authorization")
				}
				if mode == "partial failure" && calls == 7 {
					return ga4Reply(403, "private"), nil
				}
				keys := []string{"compatibility", "compatibility", "compatibility", "views", "events", "total"}
				if calls > 7 {
					t.Fatal("unexpected extra call")
				}
				return ga4Reply(200, string(reports[keys[calls-2]])), nil
			})
			root := newRootCommand(rootActions{})
			imports := &cobra.Command{Use: "import"}
			imports.AddCommand(newGA4PreviewCommand(fs, fake))
			root.AddCommand(imports)
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			args := slices.Concat([]string{"--config", "missing.yaml"}, ga4Args())
			if mode != "preview" {
				args = append(args, "--export-dir", dir)
			}
			err := ExecuteRoot(t.Context(), root, args)
			wantCalls := 7
			if mode == "redirect" || mode == "wrong scope" {
				wantCalls = 1
			}
			if calls != wantCalls || stderr.Len() != 0 || strings.Contains(stdout.String(), "private") || (err != nil && strings.Contains(err.Error(), "private")) {
				t.Fatal("unexpected calls or sensitive output")
			}
			if mode == "preview" || mode == "export" {
				if err != nil || !strings.Contains(stdout.String(), "7 complete days, 28 web views") {
					t.Fatalf("summary %q, error %v", stdout.String(), err)
				}
			} else if err == nil || stdout.Len() != 0 {
				t.Fatal("unexpected success or partial preview")
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "export" {
				if len(files) != 1 || files[0].Name() != ga4.ExportName {
					t.Fatal("expected only the explicit snapshot")
				}
				data, err := os.ReadFile(filepath.Join(dir, ga4.ExportName))
				if err != nil || bytes.Contains(data, []byte("private")) {
					t.Fatal("invalid export")
				}
			} else if len(files) != 0 {
				t.Fatal("unexpected export or cache file")
			}
		})
	}
}

func TestGA4RejectsUnusableCredentials(t *testing.T) {
	fs := afero.NewMemMapFs()
	t.Setenv("HITKEEP_GA4_CREDENTIALS_FILE", "private.json")
	for _, contents := range []string{
		`{"type":"external_account","credential_source":{"url":"https://example.org/private"}}`,
		`{"type":"authorized_user","refresh_token":"private"}`,
		`{"type":"service_account","client_email":"private","private_key":"invalid"}`,
		"private" + strings.Repeat(" ", 64<<10),
	} {
		if err := afero.WriteFile(fs, "private.json", []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ga4Authorization(t.Context(), fs, ga4TokenTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected network request")
			return nil, nil
		}))
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("expected a safe credential error")
		}
	}
}
