package importables

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"time"

	"hitkeep/api"
	"hitkeep/importables/ga4"
)

// GA4ViewsSink keeps property-local views out of the shared traffic metrics.
type GA4ViewsSink interface {
	PutGA4Views(context.Context, []ga4.Day) error
}

type GA4Provider struct{}

func NewGA4Provider() Provider { return &GA4Provider{} }

func (*GA4Provider) Descriptor() api.ImportProviderDescriptor {
	return api.ImportProviderDescriptor{
		Key:                ProviderGA4,
		Name:               "Google Analytics 4",
		AcceptedExtensions: []string{".json"},
		Capabilities:       []string{"ga4_web_views"},
	}
}

func (*GA4Provider) Validate(ctx context.Context, sources SourceSet) (*api.ImportManifest, error) {
	manifest, _, err := readGA4(ctx, sources)
	return manifest, err
}

func (*GA4Provider) Import(ctx context.Context, sources SourceSet, sink Sink) (*api.ImportManifest, error) {
	history, ok := sink.(GA4ViewsSink)
	if !ok {
		return nil, errors.New("GA4 history storage unavailable")
	}
	manifest, days, err := readGA4(ctx, sources)
	if err != nil {
		return nil, err
	}
	if err := history.PutGA4Views(ctx, days); err != nil {
		return nil, errors.New("could not save GA4 history, check for conflicting dates")
	}
	if err := sink.Flush(ctx); err != nil {
		return nil, errors.New("could not commit GA4 history")
	}
	return manifest, nil
}

func readGA4(ctx context.Context, sources SourceSet) (*api.ImportManifest, []ga4.Day, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(sources.Files) != 1 || sources.Files[0].Name != ga4.ExportName {
		return nil, nil, errors.New("upload only ga4-views-v1.json")
	}
	file := sources.Files[0]
	if file.SizeBytes <= 0 || file.SizeBytes > ga4.MaxSnapshotBytes {
		return nil, nil, errors.New("invalid GA4 snapshot size")
	}
	f, err := os.Open(file.Path)
	if err != nil {
		return nil, nil, errors.New("cannot open staged GA4 snapshot")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, ga4.MaxSnapshotBytes+1))
	if err != nil || int64(len(data)) != file.SizeBytes {
		return nil, nil, errors.New("cannot read staged GA4 snapshot")
	}
	// Bind the exact bytes parsed here to the runner's earlier hash, even
	// if a staged file was replaced between the two reads.
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != file.SHA256 {
		return nil, nil, errors.New("GA4 snapshot changed after hashing")
	}
	snapshot, err := ga4.DecodeSnapshot(data, sources.SiteDomain, time.Now())
	if err != nil {
		return nil, nil, err
	}
	first, _ := time.Parse(time.DateOnly, snapshot.From)
	last, _ := time.Parse(time.DateOnly, snapshot.To)
	n := int64(len(snapshot.Days))
	return &api.ImportManifest{
		Provider: ProviderGA4, SourceHash: sources.SourceHash, TimeZone: snapshot.TimeZone,
		DateStart: &first, DateEnd: &last, RowsScanned: n, RowsAccepted: n,
		Files: []string{ga4.ExportName}, IgnoredFiles: []string{}, MissingFiles: []string{},
		Warnings: []api.ImportWarning{},
		Datasets: []api.ImportDatasetSummary{{
			Key: "ga4_web_views", Name: "GA4 web views", Files: []string{ga4.ExportName},
			RowsScanned: n, RowsAccepted: n,
		}},
	}, snapshot.Days, nil
}
