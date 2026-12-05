package database

import (
	"context"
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
