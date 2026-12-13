package ga4

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestExportMatchesVersionedExample(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("../../tests/fixtures/imports/ga4", ExportName))
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{2, 7} {
		result, err := loadWeek(t).preview(t, week(), size, func(index int, p *page) {
			p.Quota["tokensPerHour"] = quotaStatus{Remaining: size + index}
		})
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := result.Export(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, ExportName)
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("export = %s, error %v", got, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("export is not private: %v", info.Mode())
		}
	}
}

func TestExportDoesNotPublishOnFailureOrOverwrite(t *testing.T) {
	dir := t.TempDir()
	result, err := loadWeek(t).preview(t, week(), 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := result.Export(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled export = %v", err)
	}
	if err := (&Result{}).Export(t.Context(), dir); err == nil {
		t.Fatal("exported an empty result")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("unexpected files %v, error %v", files, err)
	}

	path := filepath.Join(dir, ExportName)
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := result.Export(t.Context(), dir); err == nil {
		t.Fatal("expected conflict")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("existing file changed, error %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files %v, error %v", files, err)
	}
}

func TestSourceFingerprint(t *testing.T) {
	q := week()
	r := Result{query: q}
	source := r.snapshot().SourceSHA256
	for _, change := range []func(*Query){
		func(q *Query) { q.Host = "www.example.org" },
		func(q *Query) { q.StreamID = "123457" },
		func(q *Query) { q.PropertyID = "987655" },
	} {
		r.query = q
		change(&r.query)
		if r.snapshot().SourceSHA256 == source {
			t.Fatal("distinct sources share a fingerprint")
		}
	}
}
