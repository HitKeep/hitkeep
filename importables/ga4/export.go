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

const ExportName = "ga4-views-v1.json"

// Keep the replay contract independent of API response types and volatile
// metadata. The fingerprint identifies a source, not the contents of a file.
type snapshot struct {
	Schema       string            `json:"schema"`
	SourceSHA256 string            `json:"source_sha256"`
	Host         string            `json:"host"`
	TimeZone     string            `json:"time_zone"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Report       map[string]string `json:"report"`
	TotalViews   int64             `json:"total_views"`
	Days         []day             `json:"days"`
}

func (r *Result) snapshot() snapshot {
	q := r.query
	source := sha256.Sum256([]byte("ga4:web:" + q.PropertyID + ":" + q.StreamID + ":" + q.Host))
	return snapshot{
		Schema:       "hitkeep.ga4.views.v1",
		SourceSHA256: fmt.Sprintf("%x", source),
		Host:         q.Host,
		TimeZone:     q.TimeZone,
		From:         q.From,
		To:           q.To,
		Report: map[string]string{
			"platform":  "web",
			"dimension": "date",
			"metric":    "screenPageViews",
			"check":     "eventCount",
			"event":     "page_view",
		},
		TotalViews: r.total,
		Days:       r.days,
	}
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
	data, err := json.MarshalIndent(r.snapshot(), "", "  ")
	if err != nil {
		return errors.New("cannot encode GA4 snapshot")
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
	_, writeErr := file.Write(append(data, '\n'))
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
