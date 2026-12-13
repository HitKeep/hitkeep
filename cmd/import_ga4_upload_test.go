package hitkeepcmd

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/spf13/afero"

	"hitkeep/api"
	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
)

func ga4UploadFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../tests/fixtures/imports/ga4", ga4.ExportName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeGA4Upload(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGA4ValidationRequiresAnExplicitFile(t *testing.T) {
	t.Setenv("HITKEEP_API_TOKEN", "private")
	root := newRootCommand(rootActions{})
	root.AddCommand(newImportCommandRoute(afero.NewMemMapFs(), nil))
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	args := []string{"import", "validate", "ga4", "--site", "site", "--dir", filepath.Join(t.TempDir(), "private")}
	err := ExecuteRoot(t.Context(), root, args)
	if exit, ok := errors.AsType[*ExitError](err); !ok || exit.Code != 2 || !strings.Contains(output.String(), "--file") || strings.Contains(output.String(), "private") {
		t.Fatal("expected usage guidance before opening any directory")
	}
}

func TestGA4UploadRejectsBeforeAnyRequest(t *testing.T) {
	client := newImportAPIClient("https://example.org", "private")
	client.client.Transport = ga4TokenTransport(func(*http.Request) (*http.Response, error) {
		t.Error("sent a request for an invalid selection")
		return nil, errors.New("unexpected request")
	})
	valid := ga4UploadFixture(t)
	path := writeGA4Upload(t, ga4.ExportName, valid)
	dir := filepath.Join(t.TempDir(), ga4.ExportName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := func(contents string) []string {
		return []string{writeGA4Upload(t, ga4.ExportName, contents)}
	}
	for name, paths := range map[string][]string{
		"none":           nil,
		"multiple":       {path, path},
		"wrong name":     {writeGA4Upload(t, "private.json", valid)},
		"missing":        {filepath.Join(t.TempDir(), "private", ga4.ExportName)},
		"directory":      {dir},
		"empty":          bad(""),
		"oversize":       bad(strings.Repeat("x", ga4.MaxSnapshotBytes+1)),
		"wrong JSON":     bad(`{"type":"service_account","private_key":"private"}`),
		"extra field":    bad(strings.Replace(valid, "{", "{\"token\":\"private\",", 1)),
		"missing LF":     bad(strings.TrimSuffix(valid, "\n")),
		"invalid host":   bad(strings.Replace(valid, "example.org", "https://private.example", 1)),
		"bad total":      bad(strings.Replace(valid, `"total_views": 28`, `"total_views": 29`, 1)),
		"duplicate date": bad(strings.Replace(valid, "2026-04-02", "2026-04-01", 1)),
	} {
		t.Run(name, func(t *testing.T) {
			job, err := client.uploadAndValidate(t.Context(), "ga4", "site", paths)
			if err == nil || job != nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), string(os.PathSeparator)) {
				t.Fatal("expected a local rejection without path or file details")
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), ga4.ExportName)
		if err := os.Symlink(path, link); err != nil {
			t.Skipf("cannot create a symlink: %v", err)
		}
		if _, err := client.uploadAndValidate(t.Context(), " ga4 ", "site", []string{link}); err == nil {
			t.Fatal("followed snapshot symlink")
		}
	})
}

func TestGA4UploadSendsOnlyCheckedBytes(t *testing.T) {
	valid := strings.Replace(ga4UploadFixture(t), `"total_views": 28`, `"total_views": 9223372036854775807`, 1)
	valid = strings.Replace(valid, `"views": 7`, `"views": 9223372036854775786`, 1)
	id, fileID := uuid.New(), uuid.New()
	const base = "/api/sites/site/imports/"
	const chunkSize = 117
	for _, mode := range []string{"success", "create error", "chunk error", "conflict", "invalid job"} {
		t.Run(mode, func(t *testing.T) {
			path := writeGA4Upload(t, ga4.ExportName, valid)
			client := newImportAPIClient("https://example.org", "private")
			var sent bytes.Buffer
			var created, validated bool
			client.client.Transport = ga4TokenTransport(func(req *http.Request) (*http.Response, error) {
				if req.Body != nil {
					defer req.Body.Close()
				}
				switch req.Method + " " + req.URL.Path {
				case "POST " + base + "ga4/uploads":
					var input api.ImportUploadCreateRequest
					if created || json.UnmarshalRead(req.Body, &input) != nil || len(input.Files) != 1 {
						t.Fatal("unexpected upload metadata")
					}
					created = true
					f := input.Files[0]
					if f.Filename != ga4.ExportName || f.SizeBytes != int64(len(valid)) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(valid))) {
						t.Fatal("metadata does not identify the original snapshot")
					}
					if mode == "create error" {
						return ga4Reply(403, "private"), nil
					}
					// A second open or a deferred disk read would now send different bytes.
					if err := os.WriteFile(path, []byte(strings.Repeat("private", len(valid))), 0o600); err != nil {
						t.Fatal(err)
					}
					return ga4Reply(200, fmt.Sprintf(`{"import_id":"%s","provider":"ga4","chunk_size":%d,"files":[{"id":"%s","filename":"%s","size_bytes":%d}]}`,
						id, chunkSize, fileID, ga4.ExportName, len(valid))), nil
				case "PUT " + base + "uploads/" + id.String() + "/files/" + fileID.String() + "/chunks":
					if !created || validated || req.URL.Query().Get("offset") != strconv.Itoa(sent.Len()) || req.ContentLength != int64(min(chunkSize, len(valid)-sent.Len())) {
						t.Fatal("unexpected GA4 chunk")
					}
					if mode == "chunk error" {
						return nil, errors.New("private")
					}
					if _, err := sent.ReadFrom(req.Body); err != nil {
						t.Fatal(err)
					}
					return ga4Reply(200, "{}"), nil
				case "POST " + base + "uploads/" + id.String() + "/validate":
					if validated || sent.String() != valid {
						t.Fatal("validation requires all original snapshot bytes")
					}
					validated = true
					if mode == "conflict" {
						return ga4Reply(409, "private"), nil
					}
					if mode == "invalid job" {
						return ga4Reply(200, `{"status":"validation_failed","error":"private"}`), nil
					}
					return ga4Reply(200, fmt.Sprintf(`{"id":"%s","provider":"ga4","status":"validated"}`, id)), nil
				default:
					t.Fatal("unexpected request")
					return nil, nil
				}
			})
			job, err := client.uploadAndValidate(t.Context(), "ga4", "site", []string{path})
			if mode == "success" {
				if err != nil || !validated || job == nil || job.ID != id || job.Status != "validated" {
					t.Fatalf("expected validated snapshot, got %v", err)
				}
			} else if !created || err == nil || job != nil || strings.Contains(err.Error(), "private") {
				t.Fatal("expected sanitized GA4 upload failure")
			}
		})
	}
}
