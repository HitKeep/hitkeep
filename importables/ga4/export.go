package ga4

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	json "hitkeep/jsonapi"
)

const (
	ExportName       = "ga4-views-v1.json"
	MaxSnapshotBytes = 8 << 10
	snapshotSchema   = "hitkeep.ga4.views.v1"
)

// Snapshot holds one reconciled window. The fingerprint identifies a source,
// not the contents of a file.
type Snapshot struct {
	Schema       string            `json:"schema"`
	SourceSHA256 string            `json:"source_sha256"`
	Host         string            `json:"host"`
	TimeZone     string            `json:"time_zone"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Report       map[string]string `json:"report"`
	TotalViews   int64             `json:"total_views"`
	Days         []Day             `json:"days"`
}

func reportDefinition() map[string]string {
	return map[string]string{
		"platform":  "web",
		"dimension": "date",
		"metric":    "screenPageViews",
		"check":     "eventCount",
		"event":     "page_view",
	}
}

func (r *Result) snapshot() Snapshot {
	q := r.query
	source := sha256.Sum256([]byte("ga4:web:" + q.PropertyID + ":" + q.StreamID + ":" + q.Host))
	return Snapshot{
		Schema:       snapshotSchema,
		SourceSHA256: fmt.Sprintf("%x", source),
		Host:         q.Host,
		TimeZone:     q.TimeZone,
		From:         q.From,
		To:           q.To,
		Report:       reportDefinition(),
		TotalViews:   r.total,
		Days:         r.days,
	}
}

func (s Snapshot) encode() ([]byte, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil || len(data) >= MaxSnapshotBytes {
		return nil, errors.New("cannot encode GA4 snapshot")
	}
	return append(data, '\n'), nil
}

// Export publishes a complete file in an existing private directory. A hard
// link makes publication atomic without replacing an existing file or symlink.
func (r *Result) Export(ctx context.Context, dir string) error {
	if r == nil || len(r.days) == 0 {
		return errors.New("no reconciled GA4 preview to export")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := r.snapshot().encode()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("cannot open GA4 export directory")
	}
	defer root.Close()
	temp := ".ga4-" + rand.Text()
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("cannot create private GA4 export file")
	}
	defer func() { _ = root.Remove(temp) }()
	_, writeErr := file.Write(data)
	if err := file.Close(); err != nil || writeErr != nil {
		return errors.New("cannot write GA4 export file")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := root.Link(temp, ExportName); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("GA4 export already exists, choose a different directory")
		}
		return errors.New("cannot publish GA4 export, use a writable directory with hard link support")
	}
	return nil
}
