package database

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestPortableRoundTrip(t *testing.T) {
	f := newTransferFixture(t, true)
	ctx := t.Context()
	dir := t.TempDir()
	archive := filepath.Join(dir, "site.zip")
	requireTransferOK(t, f.manager.shared.SetActiveTenantID(ctx, f.actor, f.home))
	qr, token, err := f.manager.shared.CreateQRCode(ctx, f.site, f.actor, api.QRCodeCreateRequest{Name: "Launch", DestinationURL: "https://example.org/launch"})
	requireTransferOK(t, err)
	second, secondToken, err := f.manager.shared.CreateQRCode(ctx, f.site, f.actor, api.QRCodeCreateRequest{Name: "Second", DestinationURL: "https://example.org/second"})
	requireTransferOK(t, err)
	saved, err := f.manager.shared.SaveSegment(ctx, f.site, uuid.Nil, 0, api.SegmentDefinition{Name: "Launch", Filters: []api.Filter{{Type: "qr_code_id", Value: qr.ID.String()}}}, nil)
	requireTransferOK(t, err)
	requireTransferOK(t, f.store(t, f.home).Exec(ctx, "UPDATE hits SET qr_code_id=? WHERE site_id=?", qr.ID, f.site))
	// A provider import can write analytics before publishing its completed job.
	requireTransferOK(t, f.store(t, f.home).Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, uuid(), '2001-01-01', 99)", f.site))
	sites := []api.Site{{ID: f.site, Domain: "example.org"}}
	_, err = f.manager.WritePortableArchive(ctx, f.home, f.actor, sites, archive, dir, "test", 10<<20)
	requireTransferOK(t, err)
	raw, err := os.ReadFile(archive)
	requireTransferOK(t, err)
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("source QR token retained")
	}
	stage := filepath.Join(dir, "stage")
	captures, err := f.manager.shared.StagePortableArchive(ctx, archive, stage, 10<<20)
	requireTransferOK(t, err)
	if len(captures) != 1 || captures[0].Rows < 3 || captures[0].FirstDay == "" || captures[0].FirstDay == "2001-01-01" {
		t.Fatal("incomplete capture")
	}
	for _, split := range []bool{false, true} {
		d := newTransferFixture(t, split)
		requireTransferOK(t, d.manager.shared.SetActiveTenantID(ctx, d.actor, d.other))
		item := captures[0]
		item.Domain = "migrated.example.org"
		id, err := d.manager.RestorePortableSite(ctx, d.other, d.actor, item, stage, 2)
		requireTransferOK(t, err)
		if id == item.ID {
			t.Fatal("reused source site id")
		}
		dest := d.store(t, d.other)
		assertTableCount(t, ctx, dest, "hits", "site_id", id, 1)
		assertTableCount(t, ctx, dest, "site_activity_summary", "site_id", id, 1)
		assertTableCount(t, ctx, d.manager.shared, "site_imports", "site_id", id, 1)
		segment, err := d.manager.shared.SavedSegmentByName(ctx, id, saved.Name)
		requireTransferOK(t, err)
		code, err := d.manager.shared.GetQRCode(ctx, id, portableID(id, qr.ID.String()))
		requireTransferOK(t, err)
		if code == nil || len(segment.Filters) != 1 || segment.Filters[0].Value != code.ID.String() || code.RedirectToken == token {
			t.Fatal("QR link or filter was not remapped")
		}
		other, err := d.manager.shared.GetQRCode(ctx, id, portableID(id, second.ID.String()))
		requireTransferOK(t, err)
		if other == nil || other.Name != second.Name || other.RedirectToken == secondToken || other.RedirectToken == code.RedirectToken {
			t.Fatal("QR code credentials not rotated independently")
		}
		assertTableCount(t, ctx, dest, "hits", "qr_code_id", code.ID, 1)
		importID := portableID(id, f.ga4Job.String())
		job, release, err := d.manager.shared.SiteImportForMutation(ctx, id, importID)
		requireTransferOK(t, err)
		views, err := dest.GA4ViewsForImport(ctx, job)
		release()
		requireTransferOK(t, err)
		if views == nil || views.TotalViews != 28 || len(views.Days) != 7 || views.Partial {
			t.Fatal("incomplete imported GA4 history")
		}
		_, err = d.manager.RestorePortableSite(ctx, d.other, d.actor, item, stage, 2)
		if err == nil {
			t.Fatal("overwrote domain")
		}
		assertTableCount(t, ctx, d.manager.shared, "site_transfer_cleanup", "tenant_id", d.other, 0)
	}
	// The manifest stays parseable when a data byte is corrupted.
	z, err := zip.OpenReader(archive)
	requireTransferOK(t, err)
	start, err := z.File[0].DataOffset()
	requireTransferOK(t, err)
	requireTransferOK(t, z.Close())
	raw[start] ^= 1
	requireTransferOK(t, os.WriteFile(archive, raw, 0600))
	if _, err = f.manager.shared.StagePortableArchive(ctx, archive, filepath.Join(dir, "invalid"), 10<<20); err == nil {
		t.Fatal("corrupt data accepted")
	}
}
