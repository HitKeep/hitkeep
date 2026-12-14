package mcpserver

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/HitKeep/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	json "hitkeep/jsonapi"
)

func TestMCPProtocolVersionsAudit(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.PublicURL = "https://analytics.example"
	conf.MCPDocsEnabled = false
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	for _, version := range mcp.SupportedProtocolVersions() {
		t.Run(version, func(t *testing.T) {
			call := func(method string, params map[string]any) map[string]any {
				return descriptorWireResult(t, descriptorRequest(t, handler, token, version, method, params))
			}
			if version < "2026-07-28" {
				init := call("initialize", map[string]any{
					"protocolVersion": version, "capabilities": map[string]any{},
					"clientInfo": map[string]any{"name": "test", "version": "1"},
				})
				if init["protocolVersion"] != version || init["capabilities"].(map[string]any)["extensions"] != nil {
					t.Fatalf("incorrect legacy negotiation for %s", version)
				}
			} else {
				d := call("server/discover", nil)
				caps := d["capabilities"].(map[string]any)
				extensions, _ := caps["extensions"].(map[string]any)
				if !reflect.DeepEqual(extensions[skillsExtension], map[string]any{}) || caps["resources"] == nil {
					t.Fatalf("missing Skills capability: %v", caps)
				}
				if len(call("skills/list", nil)["skills"].([]any)) != len(skills.Names()) {
					t.Error("embedded skills require no docs connection")
				}
			}
			for _, name := range []string{"tools", "prompts", "resources"} {
				if rows, ok := call(name+"/list", nil)[name].([]any); !ok || len(rows) == 0 {
					t.Errorf("missing %s for %s", name, version)
				}
			}
		})
	}
}

func TestMCPSkillsAudit(t *testing.T) {
	store, _, token := setupMCPStore(t)
	docs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unavailable/" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	}))
	defer docs.Close()
	conf := testMCPConfig(t, docs.URL)
	conf.PublicURL = "https://analytics.example"
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	const version = "2026-07-28"
	request := func(method string, params map[string]any) *httptest.ResponseRecorder {
		return descriptorRequest(t, handler, token, version, method, params)
	}
	call := func(method string, params map[string]any) map[string]any {
		t.Helper()
		result := descriptorWireResult(t, request(method, params))
		ttl := mcpListCacheTTL
		if method == "resources/read" {
			ttl = mcpStaticResourceTTL
		}
		if result["resultType"] != "complete" || result["cacheScope"] != "private" || result["ttlMs"] != float64(ttl.Milliseconds()) {
			t.Fatalf("missing result or cache metadata for %s", method)
		}
		return result
	}
	index, err := skills.PublicIndex("")
	if err != nil {
		t.Fatal(err)
	}
	list := call("skills/list", nil)["skills"].([]any)
	if len(list) != len(index.Skills) {
		t.Fatalf("got %d skills, want %d", len(list), len(index.Skills))
	}
	for i, skill := range index.Skills {
		root := "skill://" + skill.Name + "/"
		get := call("skills/get", map[string]any{"uri": root + "SKILL.md"})
		entry := list[i].(map[string]any)
		want := map[string]any{"name": skill.Name, "description": skill.Description}
		if entry["uri"] != root+"SKILL.md" || !reflect.DeepEqual(entry["frontmatter"], want) || !reflect.DeepEqual(entry, get["skill"]) {
			t.Fatalf("incorrect manifest for %s", skill.Name)
		}
		files := entry["resources"].([]any)
		if len(files) != 2 {
			t.Fatalf("%s has %d files", skill.Name, len(files))
		}
		for j, file := range []string{"SKILL.md", "references/procedure.md"} {
			data, err := skills.PublicFile(skill.Name + "/" + file)
			if err != nil {
				t.Fatal(err)
			}
			meta := files[j].(map[string]any)
			if meta["uri"] != root+file || meta["size"] != float64(len(data)) || meta["digest"] != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
				t.Fatalf("wrong integrity metadata for %s", root+file)
			}
			result := call("resources/read", map[string]any{"uri": root + file})
			body := result["contents"].([]any)[0].(map[string]any)
			if body["uri"] != root+file || body["mimeType"] != "text/markdown" || body["text"] != string(data) {
				t.Fatalf("resource mismatch for %s", root+file)
			}
		}
	}
	for _, tc := range []struct {
		method, uri string
		code        int64
	}{
		{"skills/get", "skill://hitkeep-analytics/references/procedure.md", jsonrpc.CodeInvalidParams},
		{"skills/get", "skill://hitkeep-development/SKILL.md", jsonrpc.CodeInvalidParams},
		{"resources/read", "skill://hitkeep-development/SKILL.md", jsonrpc.CodeInvalidParams},
		{"resources/read", "hitkeep://docs/missing/", jsonrpc.CodeInvalidParams},
		{"resources/read", "hitkeep://docs/llms", jsonrpc.CodeInvalidParams},
		{"resources/read", "hitkeep://docs/unavailable/", jsonrpc.CodeInternalError},
	} {
		r := request(tc.method, map[string]any{"uri": tc.uri})
		var reply struct {
			Error *jsonrpc.Error `json:"error"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &reply); err != nil || reply.Error == nil || reply.Error.Code != tc.code {
			t.Errorf("%s %s: got %v, want %d", tc.method, tc.uri, reply.Error, tc.code)
		}
	}
	if resp := descriptorRequest(t, handler, "", version, "skills/list", nil); resp.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated skills/list returned %d", resp.Code)
	}
}
