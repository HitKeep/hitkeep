package mailpreview

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hitkeep/mailer"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata")

func TestFixturesRenderCleanInEveryLocale(t *testing.T) {
	for _, fixture := range Catalog() {
		for _, locale := range mailer.SupportedLocales() {
			t.Run(fixture.ID+"/"+locale, func(t *testing.T) {
				t.Parallel()
				rendered, err := fixture.Render(locale)
				if err != nil {
					t.Fatalf("render: %v", err)
				}
				for _, problem := range Lint(rendered) {
					t.Error(problem)
				}
				if strings.Count(rendered.Text, "\n-- \n") != 1 || strings.Contains(rendered.Text, "\n-- \n\n") {
					t.Error("expected an RFC 3676 signature separator immediately followed by a delivery reason")
				}
				if fixture.ID == "site_report_external" {
					if strings.Contains(rendered.HTML+rendered.Text, "/dashboard") || strings.Contains(rendered.HTML+rendered.Text, "/settings") || !strings.Contains(rendered.HTML, "/api/reports/unsubscribe/") {
						t.Error("external readers should only receive unsubscribe controls")
					}
				}
				golden(t, filepath.Join("testdata", fixture.ID, locale+".txt"), "Subject: "+rendered.Subject+"\n\n"+rendered.Text)
			})
		}
	}
}

func TestFixturesMatchGoldenHTML(t *testing.T) {
	for _, fixture := range Catalog() {
		t.Run(fixture.ID, func(t *testing.T) {
			t.Parallel()
			rendered, err := fixture.Render("en")
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			golden(t, filepath.Join("testdata", fixture.ID, "en.html"), rendered.HTML)
		})
	}
}

func golden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from rendered output; review and rerun with -update", path)
	}
}
