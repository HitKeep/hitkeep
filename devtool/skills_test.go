package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillMetadataRejectsInvalidFrontmatter(t *testing.T) {
	const header = "---\nname: example\ndescription: 'Example skill.'\n"
	for _, tc := range []struct{ name, data string }{
		{"unsupported field", header + "license: MIT\n---\n"},
		{"unclosed", header},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "SKILL.md")
			if err := os.WriteFile(path, []byte(tc.data), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := readSkillMetadata(path); err == nil {
				t.Fatal("invalid frontmatter was accepted")
			}
		})
	}
}

func TestRepositorySkillLayout(t *testing.T) {
	root := repositoryRoot(t)
	if err := ValidateSkillLayout(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range contributorSkills {
		assertSkillContract(t, filepath.Join(root, ".agents", "skills", name, "SKILL.md"), name)
	}
}

func assertSkillContract(t *testing.T, skillPath, name string) {
	t.Helper()
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if name != "hitkeep-i18n" && !strings.Contains(body, "explicit user approval") {
		t.Errorf("%s must require explicit user approval for CLI fallback", name)
	}
	for _, forbidden := range []string{"hashicorpmetrics", "GOFLAGS=", "make dev-seed", "demo@example.com", "demo1234"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("%s contains mutable or sensitive fact %q", name, forbidden)
		}
	}

	metadataPath := filepath.Join(filepath.Dir(skillPath), "agents", "openai.yaml")
	openAI, err := os.ReadFile(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	short := yamlQuotedValue(string(openAI), "short_description")
	if len(short) < 25 || len(short) > 64 {
		t.Errorf("%s short_description length = %d", name, len(short))
	}
	defaultPrompt := yamlQuotedValue(string(openAI), "default_prompt")
	if !strings.Contains(defaultPrompt, "$"+name) {
		t.Errorf("%s default_prompt does not invoke the skill", name)
	}
	if name == "hitkeep-development" && !strings.Contains(defaultPrompt, "MCP") {
		t.Errorf("%s default_prompt does not reinforce MCP-first execution", name)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("resolve test working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			break
		}
		root = parent
	}
	t.Fatal("resolve repository root")
	return ""
}

func yamlQuotedValue(raw, key string) string {
	prefix := "  " + key + ": \""
	for line := range strings.Lines(raw) {
		if after, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSuffix(after, "\"\n")
		}
	}
	return ""
}
