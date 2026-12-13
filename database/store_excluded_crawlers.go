package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"hitkeep/aianalytics"
)

const MaxExcludedCrawlerDays = 90

var ErrExcludedCrawlerRange = errors.New("expected 1 to 90 inclusive UTC dates")

type ExcludedCrawlerReport struct {
	From string               `json:"from"`
	To   string               `json:"to"`
	Rows []ExcludedCrawlerDay `json:"rows"`
}

type ExcludedCrawlerDay struct {
	Date        string `json:"date"`
	Product     string `json:"product"`
	Pageviews   int64  `json:"pageviews"`
	Events      int64  `json:"events"`
	WebVitals   int64  `json:"web_vitals"`
	VisibleTime int64  `json:"visible_time"`
}

type ExcludedCrawlerSignal uint8

const (
	ExcludedPageview ExcludedCrawlerSignal = iota
	ExcludedEvent
	ExcludedWebVitals
	ExcludedVisibleTime
	excludedSignalCount = iota // Array length, not a signal.
)

type crawlerKey struct {
	site    uuid.UUID
	date    string
	product string
}

type crawlerCounts [excludedSignalCount]int64

type crawlerBatch struct {
	counts map[crawlerKey]crawlerCounts
	done   chan struct{}
	err    error
}

// One active upsert and one bounded, coalesced pending batch per control store.
// A request owns each write, so no daemon, periodic buffer or shutdown flush is
// needed. Never hold pendingMu while waiting for DuckDB or the writer gate.
type excludedCrawlerWriter struct {
	gate      *connectionGate
	pendingMu sync.Mutex
	pending   *crawlerBatch
}

const maxPendingCrawlerKeys = 256

func (w *excludedCrawlerWriter) forgetPending(siteID uuid.UUID) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if w.pending != nil {
		maps.DeleteFunc(w.pending.counts, func(k crawlerKey, _ crawlerCounts) bool { return k.site == siteID })
	}
}

// RecordExcludedCrawler accepts only a known product and one rejected browser
// signal. Use receipt time, independent of client clocks and reported paths.
func (s *Store) RecordExcludedCrawler(ctx context.Context, siteID uuid.UUID, product string, signal ExcludedCrawlerSignal) error {
	if siteID == uuid.Nil || !aianalytics.KnownCrawlerProduct(product) || signal >= excludedSignalCount {
		return errors.New("invalid excluded crawler counter")
	}
	w := &s.excludedCrawlers
	key := crawlerKey{siteID, time.Now().UTC().Format(time.DateOnly), product}
	w.pendingMu.Lock()
	leader := w.pending == nil
	if leader {
		w.pending = &crawlerBatch{counts: make(map[crawlerKey]crawlerCounts), done: make(chan struct{})}
	}
	batch := w.pending
	counts, exists := batch.counts[key]
	if !exists && len(batch.counts) >= maxPendingCrawlerKeys {
		w.pendingMu.Unlock()
		return errors.New("excluded crawler batch full")
	}
	switch signal {
	case ExcludedPageview:
		counts[ExcludedPageview]++
	case ExcludedEvent:
		counts[ExcludedEvent]++
	case ExcludedWebVitals:
		counts[ExcludedWebVitals]++
	case ExcludedVisibleTime:
		counts[ExcludedVisibleTime]++
	}
	batch.counts[key] = counts
	w.pendingMu.Unlock()

	if !leader {
		select {
		case <-batch.done:
			return batch.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// One disconnected client cannot cancel other sites' counts in this batch.
	// Limit the whole operation, including waiting on a reset or site deletion.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	err := w.gate.acquire(writeCtx)
	w.pendingMu.Lock()
	w.pending = nil
	w.pendingMu.Unlock()
	if err == nil {
		err = s.writeExcludedCrawlers(writeCtx, batch.counts)
		w.gate.release()
	}
	batch.err = err
	close(batch.done)
	if batch.err == nil {
		s.pruneAfterIngest(writeCtx)
	}
	return batch.err
}

func (s *Store) writeExcludedCrawlers(ctx context.Context, batch map[crawlerKey]crawlerCounts) error {
	if len(batch) == 0 {
		return nil
	}
	args := make([]any, 0, len(batch)*7)
	for key, n := range batch {
		args = append(args, key.site, key.date, key.product, n[ExcludedPageview], n[ExcludedEvent], n[ExcludedWebVitals], n[ExcludedVisibleTime])
	}
	// A delayed request for a deleted site must not recreate any counters.
	placeholders := strings.Repeat(", (?::UUID, ?::DATE, ?, ?, ?, ?, ?)", len(batch))[2:]
	// #nosec G202 -- the only dynamic SQL is a repetition of fixed bound placeholders.
	return s.Exec(ctx, `
		INSERT INTO excluded_crawlers (site_id, day, product, pageviews, events, web_vitals, visible_time)
		SELECT c.* FROM (VALUES `+placeholders+`) c(site_id, day, product, pageviews, events, web_vitals, visible_time)
		SEMI JOIN sites s ON s.id = c.site_id
		ON CONFLICT (site_id, day, product) DO UPDATE SET
			pageviews = excluded_crawlers.pageviews + excluded.pageviews,
			events = excluded_crawlers.events + excluded.events,
			web_vitals = excluded_crawlers.web_vitals + excluded.web_vitals,
			visible_time = excluded_crawlers.visible_time + excluded.visible_time
	`, args...)
}

// Respect the same inclusive UTC cutoff as other daily data. Keep at most
// 90 dates including today, even on sites without a retention limit.
const crawlerCutoffSQL = `?::DATE - least(nullif(greatest(s.data_retention_days, 0), 0), ?::INTEGER)`

func (s *Store) pruneExcludedCrawlers(ctx context.Context, now time.Time) error {
	if err := s.Exec(ctx, `
		DELETE FROM excluded_crawlers c USING sites s
		WHERE c.site_id = s.id AND c.day < `+crawlerCutoffSQL,
		now.UTC().Format(time.DateOnly), MaxExcludedCrawlerDays-1); err != nil {
		return fmt.Errorf("prune excluded crawlers: %w", err)
	}
	return nil
}

// GetExcludedCrawlers reads observed UTC days only. A missing row is not
// evidence that no crawler visited, particularly before collection began.
func (s *Store) GetExcludedCrawlers(ctx context.Context, siteID uuid.UUID, from, to time.Time) (ExcludedCrawlerReport, error) {
	from = from.UTC().Truncate(24 * time.Hour)
	to = to.UTC().Truncate(24 * time.Hour)
	if from.Year() < 1 || to.Year() > 9999 || to.Before(from) || !to.Before(from.AddDate(0, 0, MaxExcludedCrawlerDays)) {
		return ExcludedCrawlerReport{}, ErrExcludedCrawlerRange
	}
	report := ExcludedCrawlerReport{
		From: from.Format(time.DateOnly),
		To:   to.Format(time.DateOnly),
		Rows: []ExcludedCrawlerDay{},
	}
	err := s.QueryList(ctx, `
		SELECT c.day::VARCHAR, c.product, c.pageviews, c.events, c.web_vitals, c.visible_time
		FROM excluded_crawlers c JOIN sites s ON s.id = c.site_id
		WHERE c.site_id = ? AND c.day BETWEEN ?::DATE AND ?::DATE
			AND c.day >= `+crawlerCutoffSQL+`
		ORDER BY c.day, c.product
	`, func(rows *sql.Rows) error {
		var day ExcludedCrawlerDay
		if err := rows.Scan(&day.Date, &day.Product, &day.Pageviews, &day.Events, &day.WebVitals, &day.VisibleTime); err != nil {
			return err
		}
		report.Rows = append(report.Rows, day)
		return nil
	}, siteID, report.From, report.To, time.Now().UTC().Format(time.DateOnly), MaxExcludedCrawlerDays-1)
	if err != nil {
		return ExcludedCrawlerReport{}, fmt.Errorf("read excluded crawlers: %w", err)
	}
	return report, nil
}
