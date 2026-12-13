package importables

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hitkeep/importables/ga4"
)

type historySink struct {
	captureSink
	days []ga4.Day
}

func (s *historySink) PutGA4Views(_ context.Context, days []ga4.Day) error {
	s.days = days
	return nil
}

func TestGA4ReplayBindsReadToFileHash(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("../tests/fixtures/imports/ga4", ga4.ExportName))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), ga4.ExportName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	file := SourceFile{Name: ga4.ExportName, Path: path, SizeBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	sources := SourceSet{SiteDomain: "example.org", Files: []SourceFile{file}}
	p := NewGA4Provider()
	if _, err := p.Validate(t.Context(), sources); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Import(t.Context(), sources, &captureSink{}); err == nil {
		t.Fatal("accepted generic traffic sink")
	}
	var sink historySink
	if _, err := p.Import(t.Context(), sources, &sink); err != nil || len(sink.days) != 7 || sink.captureSink != (captureSink{}) {
		t.Fatalf("unexpected writes: %+v, %v", sink, err)
	}
	changed := strings.Replace(string(data), `"views": 1`, `"views": 2`, 1)
	changed = strings.Replace(changed, `"total_views": 28`, `"total_views": 29`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	sink.days = nil
	if _, err := p.Import(t.Context(), sources, &sink); err == nil || sink.days != nil {
		t.Fatal("accepted a valid snapshot replaced after hashing")
	}
}
