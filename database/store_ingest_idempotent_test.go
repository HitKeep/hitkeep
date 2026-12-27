package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestIdempotentIngestBulkWritesReturnOnlyNewRows(t *testing.T) {
	t.Parallel()
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	hit := &api.Hit{ID: uuid.New(), SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/signup"}
	event := &api.Event{ID: uuid.New(), SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "signup"}

	for name, run := range map[string]func() (int, error){
		"hit": func() (int, error) {
			created, err := store.CreateHitsBulkIdempotent(ctx, []*api.Hit{hit, hit})
			return len(created), err
		},
		"event": func() (int, error) {
			created, err := store.CreateEventsBulkIdempotent(ctx, []*api.Event{event, event})
			return len(created), err
		},
	} {
		t.Run(name, func(t *testing.T) {
			first, err := run()
			if err != nil || first != 1 {
				t.Fatalf("first write: created=%d err=%v", first, err)
			}
			second, err := run()
			if err != nil || second != 0 {
				t.Fatalf("retry write: created=%d err=%v", second, err)
			}
		})
	}
}

func TestIdempotentIngestBulkMixedNilAndPreAssignedIDs(t *testing.T) {
	t.Parallel()
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	existingHitID := uuid.New()
	if _, err := store.CreateHitsBulkIdempotent(ctx, []*api.Hit{
		{ID: existingHitID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/existing"},
	}); err != nil {
		t.Fatalf("seed hit: %v", err)
	}

	freshHitID := uuid.New()
	nilHit1 := &api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/nil-1"}
	nilHit2 := &api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/nil-2"}
	createdHits, err := store.CreateHitsBulkIdempotent(ctx, []*api.Hit{
		nilHit1,
		{ID: existingHitID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/dup-db"},
		{ID: freshHitID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/fresh"},
		{ID: freshHitID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/dup-batch"},
		nilHit2,
	})
	if err != nil {
		t.Fatalf("CreateHitsBulkIdempotent mixed: %v", err)
	}
	if len(createdHits) != 3 {
		t.Fatalf("expected 3 created hits, got %d", len(createdHits))
	}
	if nilHit1.ID == uuid.Nil || nilHit2.ID == uuid.Nil || nilHit1.ID == nilHit2.ID {
		t.Fatalf("expected distinct minted hit IDs, got %s and %s", nilHit1.ID, nilHit2.ID)
	}

	existingEventID := uuid.New()
	if _, err := store.CreateEventsBulkIdempotent(ctx, []*api.Event{
		{ID: existingEventID, SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "existing"},
	}); err != nil {
		t.Fatalf("seed event: %v", err)
	}

	freshEventID := uuid.New()
	nilEvent := &api.Event{SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "nil-event"}
	createdEvents, err := store.CreateEventsBulkIdempotent(ctx, []*api.Event{
		nilEvent,
		{ID: existingEventID, SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "dup-db"},
		{ID: freshEventID, SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "fresh"},
		{ID: freshEventID, SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "dup-batch"},
	})
	if err != nil {
		t.Fatalf("CreateEventsBulkIdempotent mixed: %v", err)
	}
	if len(createdEvents) != 2 {
		t.Fatalf("expected 2 created events, got %d", len(createdEvents))
	}
	if nilEvent.ID == uuid.Nil {
		t.Fatal("expected minted event ID")
	}
}

func TestCreateHitsBulkIngestFastPathAndTimestampBoundedDedup(t *testing.T) {
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)

	freshID := uuid.New()
	freshHit := &api.Hit{ID: freshID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/first-attempt"}
	created, err := store.CreateHitsBulkIngest(ctx, []*api.Hit{freshHit}, nil, true)
	if err != nil || len(created) != 1 {
		t.Fatalf("first-attempt fresh ingest: created=%d err=%v", len(created), err)
	}

	// Redelivery with same ID & timestamp in dedup slice must be deduplicated under timestamp bounds.
	newID := uuid.New()
	retryCreated, err := store.CreateHitsBulkIngest(ctx, nil, []*api.Hit{
		{ID: freshID, SiteID: site.ID, SessionID: freshHit.SessionID, PageID: freshHit.PageID, Timestamp: now, Path: "/first-attempt"},
		{ID: newID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now.Add(time.Second), Path: "/second"},
	}, true)
	if err != nil || len(retryCreated) != 1 || retryCreated[0].ID != newID {
		t.Fatalf("bounded redelivery dedup: created=%+v err=%v", retryCreated, err)
	}

	// Same ID appearing in both fresh and dedup in one batch must only insert once.
	sharedID := uuid.New()
	mixedCreated, err := store.CreateHitsBulkIngest(ctx,
		[]*api.Hit{{ID: sharedID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/shared"}},
		[]*api.Hit{{ID: sharedID, SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/shared"}},
		true,
	)
	if err != nil || len(mixedCreated) != 1 {
		t.Fatalf("fresh+dedup collision: created=%d err=%v", len(mixedCreated), err)
	}

	// Missing wire timestamp on retry must fall back to an unbounded lookup and deduplicate the committed row.
	zeroRetryCreated, err := store.CreateHitsBulkIngest(ctx, nil, []*api.Hit{
		{ID: freshID, SiteID: site.ID, SessionID: freshHit.SessionID, PageID: freshHit.PageID, Path: "/first-attempt"},
	}, true)
	if err != nil || len(zeroRetryCreated) != 0 {
		t.Fatalf("zero-timestamp retry dedup: created=%d err=%v", len(zeroRetryCreated), err)
	}
}

func TestIngestRetriesConflictingActivityWithoutDuplicatingHit(t *testing.T) {
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := t.Context()
	now := time.Now().UTC()
	event := &api.Event{ID: uuid.New(), SiteID: site.ID, SessionID: uuid.New(), Timestamp: now, Name: "purchase"}
	if _, err := store.CreateEventsBulkIngest(ctx, []*api.Event{event}, nil, true); err != nil {
		t.Fatal(err)
	}
	hits := []*api.Hit{{SiteID: site.ID, SessionID: event.SessionID, PageID: uuid.New(), Timestamp: now, Path: "/"}}
	write, err := store.prepareHitActivity(ctx, hits)
	if err != nil {
		t.Fatal(err)
	}

	// Hold a competing update through the first upsert, then let the writer finish.
	writeEvent, err := store.prepareEventActivity(ctx, []*api.Event{event})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	if err := writeEvent(other); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	err = store.createHitsBulk(ctx, hits, false, func(tx *sql.Tx) error {
		attempts++
		err := write(tx)
		if attempts == 1 {
			if commitErr := other.Commit(); commitErr != nil {
				t.Fatal(commitErr)
			}
		}
		return err
	})
	if err != nil || attempts != 2 {
		t.Fatalf("hit write took %d attempts: %v", attempts, err)
	}
	var rows, hitCount, eventCount int
	if err := store.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM hits), hits, events FROM site_activity_hourly_counts WHERE site_id = ?", site.ID).Scan(&rows, &hitCount, &eventCount); err != nil || rows != 1 || hitCount != 1 || eventCount != 2 {
		t.Fatalf("rows=%d hits=%d events=%d: %v", rows, hitCount, eventCount, err)
	}
}

func TestIngestBatchRollsBackRowsAndActivityTogether(t *testing.T) {
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := t.Context()
	now := time.Now().UTC()
	hit := &api.Hit{ID: uuid.New(), SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/"}
	event := &api.Event{ID: uuid.New(), SiteID: site.ID, SessionID: hit.SessionID, Timestamp: now, Name: "purchase"}
	persistHit := func() error { _, err := store.CreateHitsBulkIngest(ctx, nil, []*api.Hit{hit}, true); return err }
	persistEvent := func() error { _, err := store.CreateEventsBulkIngest(ctx, nil, []*api.Event{event}, true); return err }
	if err := store.Exec(ctx, "ALTER TABLE site_activity_hourly_counts RENAME TO saved_counts"); err != nil {
		t.Fatal(err)
	}
	if err := persistHit(); err == nil {
		t.Fatal("expected missing activity table to fail hit batch")
	}
	if err := persistEvent(); err == nil {
		t.Fatal("expected missing activity table to fail event batch")
	}
	var rows int
	if err := store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM hits) + (SELECT count(*) FROM events) + (SELECT count(*) FROM rollup_dirty_buckets) + (SELECT count(*) FROM site_activity_summary)`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows after rollback = %d, want 0: %v", rows, err)
	}
	if err := store.Exec(ctx, "ALTER TABLE saved_counts RENAME TO site_activity_hourly_counts"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := persistHit(); err != nil {
			t.Fatal(err)
		}
		if err := persistEvent(); err != nil {
			t.Fatal(err)
		}
	}
	var hits, events int
	if err := store.db.QueryRowContext(ctx, "SELECT hits, events FROM site_activity_hourly_counts WHERE site_id = ?", site.ID).Scan(&hits, &events); err != nil || hits != 1 || events != 1 {
		t.Fatalf("activity after redelivery = %d hits, %d events, want 1 each: %v", hits, events, err)
	}
}

func TestIngestHitWaitsForEventActivityBeforeOpeningTransaction(t *testing.T) {
	store, _, site := setupAppenderStore(t)
	defer store.Close()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	session := uuid.New()
	first := &api.Event{ID: uuid.New(), SiteID: site.ID, SessionID: session, Timestamp: now, Name: "start"}
	if _, err := store.CreateEventsBulkIngest(ctx, []*api.Event{first}, nil, true); err != nil {
		t.Fatal(err)
	}
	events := []*api.Event{{ID: uuid.New(), SiteID: site.ID, SessionID: session, Timestamp: now, Name: "purchase"}}
	hits := []*api.Hit{{ID: uuid.New(), SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: now, Path: "/"}}
	write, err := store.prepareEventActivity(ctx, events)
	if err != nil {
		t.Fatal(err)
	}
	// Hold a real summary update through the hit deadline. A competing
	// transaction would exhaust its conflict retry while the event is open.
	err = store.createEventsBulk(ctx, events, func(tx *sql.Tx) error {
		if err := write(tx); err != nil {
			return err
		}
		wait, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		if _, err := store.CreateHitsBulkIngest(wait, hits, nil, true); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("hit submitted during event update: got %v, want deadline exceeded", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := store.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM hits) + (SELECT count(*) FROM rollup_dirty_buckets)").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("timed out hit wrote %d rows: %v", rows, err)
	}
	for _, want := range []int{1, 0} {
		if created, err := store.CreateHitsBulkIngest(ctx, nil, hits, true); err != nil || len(created) != want {
			t.Fatalf("hit redelivery created %d rows, want %d: %v", len(created), want, err)
		}
	}
	if created, err := store.CreateEventsBulkIngest(ctx, nil, events, true); err != nil || len(created) != 0 {
		t.Fatalf("event redelivery created %d rows: %v", len(created), err)
	}
	var hitRows, eventRows, hitCount, eventCount int
	err = store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM hits), (SELECT count(*) FROM events), hits, events
		FROM site_activity_hourly_counts WHERE site_id = ?`, site.ID).Scan(&hitRows, &eventRows, &hitCount, &eventCount)
	if err != nil || hitRows != 1 || eventRows != 2 || hitCount != 1 || eventCount != 2 {
		t.Fatalf("rows %d/%d activity %d/%d: %v", hitRows, eventRows, hitCount, eventCount, err)
	}
}
