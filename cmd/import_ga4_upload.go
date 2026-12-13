package hitkeepcmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables/ga4"
)

// Inspect the entire snapshot before sending even its metadata. A mistaken
// selection could contain a service account key. Never reopen the path.
func readGA4Upload(paths []string) ([]byte, error) {
	if len(paths) != 1 || filepath.Base(paths[0]) != ga4.ExportName {
		return nil, errors.New("select only the ga4-views-v1.json file created by ga4-preview")
	}
	path := paths[0]
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > ga4.MaxSnapshotBytes {
		return nil, errors.New("expected a regular, nonempty ga4-views-v1.json file up to 8 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open GA4 snapshot")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return nil, errors.New("GA4 snapshot changed before reading")
	}
	data, err := io.ReadAll(io.LimitReader(f, ga4.MaxSnapshotBytes+1))
	if err != nil || int64(len(data)) != opened.Size() {
		return nil, errors.New("cannot read the complete GA4 snapshot")
	}
	if err := ga4.ValidateSnapshot(data, time.Now()); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *importAPIClient) uploadGA4(ctx context.Context, siteID string, paths []string) (*api.ImportJob, error) {
	data, err := readGA4Upload(paths)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	file := api.ImportUploadFileInput{Filename: ga4.ExportName, SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	upload, err := c.createUpload(ctx, "ga4", siteID, []api.ImportUploadFileInput{file})
	if err != nil || upload.Provider != "ga4" || upload.ImportID == uuid.Nil || len(upload.Files) != 1 ||
		upload.Files[0].ID == uuid.Nil || upload.Files[0].Filename != file.Filename || upload.Files[0].SizeBytes != file.SizeBytes {
		return nil, errors.New("cannot create GA4 upload, check the site and import permissions")
	}
	if err := c.uploadChunks(ctx, siteID, upload, upload.Files[0], bytes.NewReader(data), file.SizeBytes); err != nil {
		return nil, errors.New("GA4 upload interrupted, check import history before retrying")
	}
	job, err := c.validateUpload(ctx, siteID, upload.ImportID.String())
	if err != nil || job.ID != upload.ImportID || job.Provider != "ga4" || job.Status != "validated" || job.Error != "" {
		return nil, errors.New("GA4 validation failed, check the destination hostname and existing GA4 dates")
	}
	return job, nil
}
