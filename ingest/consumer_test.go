package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/nsqio/go-nsq"
	"github.com/nsqio/nsq/nsqd"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/realtime"
	"hitkeep/testutil/testdb"
	"hitkeep/webhooks"
)

func testBatchLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestGoalConversionEventsAreStableAndPrivacySafe(t *testing.T) {
	t.Parallel()
	siteID := uuid.New()
	goalID := uuid.New()
	sourceID := uuid.New()
	occurredAt := time.Now().UTC()
	goals := []api.Goal{
		{ID: goalID, SiteID: siteID, Name: "Signup", Type: "event", Value: "signup"},
		{ID: uuid.New(), SiteID: siteID, Name: "Other", Type: "event", Value: "other"},
	}

	event := &api.Event{ID: sourceID, SiteID: siteID, SessionID: uuid.New(), Name: "signup", Timestamp: occurredAt, Properties: map[string]any{"plan": "pro"}, TrackerSource: "private"}
	source := goalConversionSource{event: event, id: sourceID, siteID: siteID, sourceType: "event", value: "signup", occurredAt: occurredAt}
	first := goalConversionEvents(goals, source)
	second := goalConversionEvents(goals, source)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("expected one goal conversion, got first=%+v second=%+v", first, second)
	}
	if first[0].Type != webhooks.EventGoalConverted || first[0].ID == uuid.Nil || first[0].ID != second[0].ID {
		t.Fatalf("expected stable goal.converted event ID, got first=%+v second=%+v", first[0], second[0])
	}
	data := first[0].Data.(webhooks.ConversionData)
	if data.Goal.ID != goalID || data.Goal.Name != "Signup" || data.Actor != nil || !first[0].OccurredAt.Equal(occurredAt) {
		t.Fatalf("unexpected conversion: %+v", first[0])
	}
	if got := data.Source.(webhooks.EventSource); got.Properties["plan"] != "pro" || got.SessionID != event.SessionID {
		t.Fatalf("missing event context: %+v", got)
	}
	event.Properties = nil
	if source.snapshot().(webhooks.EventSource).Properties == nil {
		t.Fatal("absent properties must encode as an object")
	}
	private, campaign := "private", "winter"
	hit := &api.Hit{ID: sourceID, SessionID: event.SessionID, Timestamp: occurredAt, Path: "/checkout", UTMCampaign: &campaign, UserAgent: &private, Language: &private, CountryCode: &private, QRCodeID: &sourceID, TrackerSource: private}
	pageview := goalConversionSource{hit: hit}.snapshot()
	body, err := json.Marshal(pageview)
	if err != nil || !strings.Contains(string(body), `"utm_campaign":"winter"`) || !strings.Contains(string(body), `"path":"/checkout"`) || strings.Contains(string(body), "private") || strings.Contains(string(body), "qr_code_id") {
		t.Fatalf("unexpected pageview: %s, %v", body, err)
	}
}

type conversionBatchEmitter struct {
	hasSubscribers bool
	checks         int
	emitCalls      int
	batchCalls     int
	events         []webhooks.Event
	err            error
}

func (e *conversionBatchEmitter) HasSubscribers(context.Context, *uuid.UUID, string) (bool, error) {
	e.checks++
	return e.hasSubscribers, nil
}

func (e *conversionBatchEmitter) Emit(_ context.Context, event webhooks.Event) (webhooks.Emission, error) {
	e.emitCalls++
	e.events = append(e.events, event)
	return webhooks.Emission{EventID: event.ID}, nil
}

func (e *conversionBatchEmitter) EmitBatch(_ context.Context, events []webhooks.Event) ([]webhooks.Emission, error) {
	e.batchCalls++
	e.events = append(e.events, events...)
	return make([]webhooks.Emission, len(events)), e.err
}

func TestConsumerPropagatesConversionOutboxFailureForSafeRetry(t *testing.T) {
	expected := errors.New("outbox unavailable")
	emitter := &conversionBatchEmitter{hasSubscribers: true, err: expected}
	consumer := &Consumer{logger: testBatchLogger(), webhookEmitter: emitter}
	err := consumer.emitGoalConversions(context.Background(), []webhooks.Event{{ID: uuid.New(), Type: webhooks.EventGoalConverted}})
	if !errors.Is(err, expected) {
		t.Fatalf("expected outbox error to requeue ingest, got %v", err)
	}
}

func TestConsumerRetryAfterConversionOutboxFailureDoesNotDuplicateSourceEvent(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })
	userID, err := store.CreateUser(ctx, "conversion-retry@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "conversion-retry.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := store.CreateGoal(ctx, &api.Goal{SiteID: site.ID, Name: "Signup", Type: "event", Value: "signup"}); err != nil {
		t.Fatalf("create goal: %v", err)
	}
	source := api.Event{SiteID: site.ID, SessionID: uuid.New(), Name: "signup", Timestamp: time.Now().UTC()}
	expected := errors.New("outbox unavailable")
	emitter := &conversionBatchEmitter{hasSubscribers: true, err: expected}
	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	consumer.SetWebhookEmitter(emitter)
	t.Cleanup(consumer.Stop)

	body, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := deliverAndWait(consumer.handleEvent, nsq.NewMessage(nsq.MessageID{}, body)); !errors.Is(err, errRequeued) {
		t.Fatalf("outbox failure should requeue delivery, got %v", err)
	}
	emitter.err = nil
	if err := deliverAndWait(consumer.handleEvent, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE site_id = ?", site.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("source retry was not idempotent: count=%d err=%v", count, err)
	}
	if emitter.batchCalls != 2 || len(emitter.events) != 2 || emitter.events[0].ID != emitter.events[1].ID {
		t.Fatalf("conversion retry did not preserve stable event identity: %+v", emitter)
	}
}

func TestConsumerSkipsGoalLookupWithoutConversionSubscribers(t *testing.T) {
	emitter := &conversionBatchEmitter{hasSubscribers: false}
	consumer := &Consumer{logger: testBatchLogger(), webhookEmitter: emitter}
	if err := consumer.emitHitGoalConversions(t.Context(), &database.Store{}, []*api.Hit{{SiteID: uuid.New(), Path: "/signup"}}); err != nil {
		t.Fatalf("emit hit goal conversions without subscribers: %v", err)
	}

	if emitter.checks != 1 || emitter.emitCalls != 0 || emitter.batchCalls != 0 {
		t.Fatalf("unexpected emission work: %+v", emitter)
	}
}

func TestConsumerBulkEmitsGoalConversions(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	userID, err := store.CreateUser(ctx, "conversion-batch@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "conversion-batch.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	siteID := site.ID
	if err := store.CreateGoal(ctx, &api.Goal{SiteID: siteID, Name: "Signup", Type: "event", Value: "signup"}); err != nil {
		t.Fatalf("create goal: %v", err)
	}
	emitter := &conversionBatchEmitter{hasSubscribers: true}
	consumer := &Consumer{logger: testBatchLogger(), webhookEmitter: emitter}
	if err := consumer.emitEventGoalConversions(ctx, store, []*api.Event{
		{ID: uuid.New(), SiteID: siteID, Name: "signup", Timestamp: time.Now()},
		{ID: uuid.New(), SiteID: siteID, Name: "signup", Timestamp: time.Now()},
	}); err != nil {
		t.Fatalf("emit event goal conversions: %v", err)
	}

	if emitter.checks != 1 || emitter.batchCalls != 1 || emitter.emitCalls != 0 || len(emitter.events) != 2 {
		t.Fatalf("expected one batch emission for two conversions, got %+v", emitter)
	}
}

func TestStoreBatcherFlushesByStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		storeA := &database.Store{}
		storeB := &database.Store{}

		var mu sync.Mutex
		flushed := make(map[*database.Store]int)
		batcher := newStoreBatcher("hit", testBatchLogger(), 3, time.Hour, time.Second, func(store *database.Store, _ context.Context, hits []*api.Hit) error {
			mu.Lock()
			flushed[store] += len(hits)
			mu.Unlock()
			return nil
		})
		defer batcher.Stop()

		results := make([]<-chan error, 0, 3)
		for _, item := range []batchItem[*api.Hit]{
			{store: storeA, value: &api.Hit{Path: "/pricing"}},
			{store: storeA, value: &api.Hit{Path: "/signup"}},
			{store: storeB, value: &api.Hit{Path: "/docs"}},
		} {
			result, err := batcher.enqueueWithResult(item)
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			results = append(results, result)
		}

		for _, result := range results {
			if err := <-result; err != nil {
				t.Fatalf("unexpected batch error: %v", err)
			}
		}

		if flushed[storeA] != 2 {
			t.Fatalf("expected storeA to flush 2 hits, got %d", flushed[storeA])
		}
		if flushed[storeB] != 1 {
			t.Fatalf("expected storeB to flush 1 hit, got %d", flushed[storeB])
		}
	})
}

func TestStoreBatcherFlushesOnIntervalAndPropagatesError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		expectedErr := errors.New("boom")
		batcher := newStoreBatcher("event", testBatchLogger(), 10, 10*time.Millisecond, time.Second, func(_ *database.Store, _ context.Context, _ []*api.Event) error {
			return expectedErr
		})
		defer batcher.Stop()

		result, err := batcher.enqueueWithResult(batchItem[*api.Event]{
			store: &database.Store{},
			value: &api.Event{Name: "signup"},
		})
		if err != nil {
			t.Fatalf("enqueue: %v", err)
		}

		if gotErr := <-result; !errors.Is(gotErr, expectedErr) {
			t.Fatalf("expected %v, got %v", expectedErr, gotErr)
		}
	})
}

func TestStoreBatcherFlushesStoresConcurrentlyAndCoalesces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		storeA := &database.Store{}
		storeB := &database.Store{}

		storeAStarted := make(chan struct{}, 1)
		releaseStoreA := make(chan struct{})
		var mu sync.Mutex
		storeABatches := []int{}

		batcher := newStoreBatcher("hit", testBatchLogger(), 2, time.Hour, time.Second, func(store *database.Store, _ context.Context, hits []*api.Hit) error {
			if store == storeA {
				mu.Lock()
				call := len(storeABatches)
				storeABatches = append(storeABatches, len(hits))
				mu.Unlock()
				if call == 0 {
					storeAStarted <- struct{}{}
					<-releaseStoreA
				}
			}
			return nil
		})
		defer batcher.Stop()

		resA1, err := batcher.enqueueWithResult(batchItem[*api.Hit]{store: storeA, value: &api.Hit{Path: "/a1"}})
		if err != nil {
			t.Fatalf("enqueue a1: %v", err)
		}
		resB1, err := batcher.enqueueWithResult(batchItem[*api.Hit]{store: storeB, value: &api.Hit{Path: "/b1"}})
		if err != nil {
			t.Fatalf("enqueue b1: %v", err)
		}

		<-storeAStarted

		// storeB must finish while storeA is still blocked.
		if err := <-resB1; err != nil {
			t.Fatalf("storeB flush failed: %v", err)
		}

		// Dispatch two more full batches for storeA while its first flush is blocked;
		// they must coalesce into a single follow-up persist call.
		var pendingA []<-chan error
		for i := range 4 {
			res, err := batcher.enqueueWithResult(batchItem[*api.Hit]{store: storeA, value: &api.Hit{Path: "/coalesce"}})
			if err != nil {
				t.Fatalf("enqueue coalesce %d: %v", i, err)
			}
			pendingA = append(pendingA, res)
		}
		synctest.Wait()
		close(releaseStoreA)

		if err := <-resA1; err != nil {
			t.Fatalf("storeA first flush error: %v", err)
		}
		for i, res := range pendingA {
			if err := <-res; err != nil {
				t.Fatalf("storeA coalesced item %d error: %v", i, err)
			}
		}

		mu.Lock()
		got := append([]int(nil), storeABatches...)
		mu.Unlock()
		if len(got) != 2 || got[0] != 1 || got[1] != 4 {
			t.Fatalf("expected storeA batches [1 4] via coalescing, got %v", got)
		}
	})
}

func TestHitBatcherCoalescesWhileWaitingForWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		waiting := &database.Store{}
		var batches []int
		batcher := newStoreBatcher("hit", testBatchLogger(), 1, time.Hour, time.Second, func(store *database.Store, _ context.Context, hits []int) error {
			if store != waiting {
				<-release
			} else {
				batches = append(batches, len(hits))
			}
			return nil
		})
		var results []<-chan error
		enqueue := func(store *database.Store) {
			result, err := batcher.enqueueWithResult(batchItem[int]{store: store})
			if err != nil {
				t.Fatal(err)
			}
			results = append(results, result)
		}
		for range hitStoreWriters {
			enqueue(&database.Store{})
		}
		synctest.Wait()
		for range 3 {
			enqueue(waiting)
			synctest.Wait()
		}
		if len(batches) != 0 {
			t.Error("waiting store started before a writer was available")
		}
		close(release)
		batcher.Stop()
		for _, result := range results {
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		}
		if len(batches) != 1 || batches[0] != 3 {
			t.Fatalf("expected one batch of 3, got %v", batches)
		}
	})
}

func TestConsumerPersistsHitCanonicalTimestampFromMessage(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })

	userID, err := store.CreateUser(ctx, "consumer-hit@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "consumer-hit.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	canonical := time.Date(2026, 4, 3, 12, 30, 45, 0, time.UTC)
	hit := api.Hit{
		SiteID:    site.ID,
		SessionID: uuid.New(),
		PageID:    uuid.New(),
		Timestamp: canonical,
		Path:      "/docs",
	}
	body, err := json.Marshal(hit)
	if err != nil {
		t.Fatalf("marshal hit: %v", err)
	}

	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	t.Cleanup(consumer.Stop)
	if err := deliverAndWait(consumer.handleHit, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleHit: %v", err)
	}
	if err := deliverAndWait(consumer.handleHit, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleHit: %v", err)
	}

	hits, err := store.GetHits(ctx, api.HitQueryParams{
		SiteID: site.ID,
		Start:  canonical.Add(-time.Minute),
		End:    canonical.Add(time.Minute),
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("GetHits: %v", err)
	}
	if hits.Total != 1 {
		t.Fatalf("expected 1 persisted hit, got %d", hits.Total)
	}
	if !hits.Data[0].Timestamp.Equal(canonical) {
		t.Fatalf("expected timestamp %s, got %s", canonical, hits.Data[0].Timestamp)
	}
}

func TestConsumerPersistsEventCanonicalTimestampFromMessage(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })

	userID, err := store.CreateUser(ctx, "consumer-event@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "consumer-event.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	canonical := time.Date(2026, 4, 4, 8, 15, 0, 0, time.UTC)
	event := api.Event{
		SiteID:     site.ID,
		SessionID:  uuid.New(),
		Name:       "signup_started",
		Properties: map[string]any{"plan": "pro"},
		Timestamp:  canonical,
	}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	t.Cleanup(consumer.Stop)
	if err := deliverAndWait(consumer.handleEvent, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleEvent: %v", err)
	}

	series, err := store.GetEventTimeseries(ctx, api.EventTimeseriesParams{
		SiteID:    site.ID,
		EventName: "signup_started",
		Start:     canonical.Add(-time.Minute),
		End:       canonical.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("GetEventTimeseries: %v", err)
	}
	var total int
	for _, point := range series {
		total += point.Count
	}
	if total != 1 {
		t.Fatalf("expected 1 persisted event in canonical range, got %d points=%+v", total, series)
	}
}

func TestConsumerPublishesRealtimeAfterPersistingEvents(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })

	userID, err := store.CreateUser(ctx, "consumer-realtime@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "consumer-realtime.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	broker := realtime.NewBroker()
	sub, _, _ := broker.Subscribe(site.ID, "")
	defer sub.Close()

	canonical := time.Date(2026, 4, 4, 8, 15, 0, 0, time.UTC)
	event := api.Event{
		SiteID:     site.ID,
		SessionID:  uuid.New(),
		Name:       "purchase",
		Properties: map[string]any{"value": 42},
		Timestamp:  canonical,
	}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, broker)
	t.Cleanup(consumer.Stop)
	if err := deliverAndWait(consumer.handleEvent, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleEvent: %v", err)
	}

	select {
	case changed := <-sub.Events():
		if changed.Name != realtime.EventAnalyticsChanged {
			t.Fatalf("expected changed event, got %q", changed.Name)
		}
		if changed.Counts[realtime.KindEvents] != 1 || changed.Counts[realtime.KindEcommerce] != 1 {
			t.Fatalf("expected event and ecommerce counts, got %+v", changed.Counts)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for realtime event")
	}
}

func TestConsumerPersistsWebVitalCanonicalTimestampFromMessage(t *testing.T) {
	ctx := context.Background()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })

	userID, err := store.CreateUser(ctx, "consumer-vital@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "consumer-vital.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	canonical := time.Date(2026, 4, 5, 9, 45, 0, 0, time.UTC)
	navType := "navigate"
	vital := api.WebVital{
		SiteID:         site.ID,
		SessionID:      uuid.New(),
		PageID:         uuid.New(),
		Metric:         api.WebVitalLCP,
		Value:          4100,
		Path:           "/pricing",
		NavigationType: &navType,
		Timestamp:      canonical,
		TrackerSource:  "browser",
		TrackerVersion: "dev",
	}
	body, err := json.Marshal(vital)
	if err != nil {
		t.Fatalf("marshal web vital: %v", err)
	}

	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	t.Cleanup(consumer.Stop)
	if err := deliverAndWait(consumer.handleWebVital, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleWebVital: %v", err)
	}
	if err := deliverAndWait(consumer.handleWebVital, nsq.NewMessage(nsq.MessageID{}, body)); err != nil {
		t.Fatalf("handleWebVital: %v", err)
	}

	summary, err := store.GetWebVitalsSummary(ctx, api.WebVitalsParams{
		SiteID: site.ID,
		Start:  canonical.Add(-time.Minute),
		End:    canonical.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("GetWebVitalsSummary: %v", err)
	}
	if len(summary) != 1 {
		t.Fatalf("expected 1 summary metric, got %d: %+v", len(summary), summary)
	}
	got := summary[0]
	if got.Metric != api.WebVitalLCP {
		t.Fatalf("expected LCP metric, got %q", got.Metric)
	}
	if got.Rating != api.WebVitalRatingPoor {
		t.Fatalf("expected poor rating, got %q", got.Rating)
	}
	if got.P75 != 4100 {
		t.Fatalf("expected p75 4100, got %f", got.P75)
	}
}

func TestConsumerFirstAttemptAndRedeliveryDeduplication(t *testing.T) {
	ctx := t.Context()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })
	userID, err := store.CreateUser(ctx, "retry-attempt@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "retry-attempt.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	t.Cleanup(consumer.Stop)

	hit := api.Hit{
		SiteID:     site.ID,
		SessionID:  uuid.New(),
		PageID:     uuid.New(),
		Timestamp:  time.Now().UTC().Truncate(time.Microsecond),
		Path:       "/attempt-test",
		StatusCode: new(503),
	}
	body, err := json.Marshal(hit)
	if err != nil {
		t.Fatal(err)
	}

	var msgID nsq.MessageID
	copy(msgID[:], "0123456789abcdef")

	firstMsg := nsq.NewMessage(msgID, body)
	firstMsg.Attempts = 1
	if err := deliverAndWait(consumer.handleHit, firstMsg); err != nil {
		t.Fatalf("first attempt: %v", err)
	}

	retryMsg := nsq.NewMessage(msgID, body)
	retryMsg.Attempts = 2
	if err := deliverAndWait(consumer.handleHit, retryMsg); err != nil {
		t.Fatalf("retry attempt: %v", err)
	}

	var count int
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM hits WHERE site_id = ? AND status_code = 503", site.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected 1 deduplicated hit across attempt 1 + redelivery 2, got count=%d err=%v", count, err)
	}
}

func TestQueuedHitFollowsTransferWithoutUsingRetryBudget(t *testing.T) {
	ctx := t.Context()
	store := setupConsumerStore(t)
	mgr := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = mgr.Close() })
	userID, err := store.CreateUser(ctx, "transfer@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "transfer.example.com")
	if err != nil {
		t.Fatal(err)
	}
	from, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	to := uuid.New()
	if err := store.Exec(ctx, "INSERT INTO tenants (id, name, is_default, created_at) VALUES (?, 'Destination', FALSE, now())", to); err != nil {
		t.Fatal(err)
	}

	opts := nsqd.NewOptions()
	opts.DataPath = t.TempDir()
	opts.TCPAddress, opts.HTTPAddress = "127.0.0.1:0", "127.0.0.1:0"
	opts.MemQueueSize = 0
	broker, err := nsqd.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.Exit)
	// Include the writer in NSQ's initial scan. Its channel refresh interval
	// is as long as the test's delivery deadline.
	broker.GetTopic("hits").GetChannel("db-writer")
	go func() {
		if err := broker.Main(); err != nil {
			t.Errorf("serve NSQ: %v", err)
		}
	}()
	consumer := NewConsumer(mgr, testBatchLogger(), slog.LevelWarn, nil)
	consumer.SetEmbeddedProducer(&EmbeddedProducer{Broker: broker, MaxMsgSize: opts.MaxMsgSize})
	t.Cleanup(consumer.Stop)
	reader, err := nsq.NewConsumer("hits", "db-writer", newIngestConsumerConfig())
	if err != nil {
		t.Fatal(err)
	}
	reader.SetLogger(nil, nsq.LogLevelError)
	delivered := make(chan *nsq.Message, 2)
	reader.AddHandler(nsq.HandlerFunc(func(m *nsq.Message) error {
		if m.Attempts == 4 {
			m.RequeueWithoutBackoff(0) // The first database write after transfer fails.
		}
		delivered <- m
		return nil
	}))
	t.Cleanup(func() { reader.Stop(); <-reader.StopChan })
	if err := reader.ConnectToNSQD(broker.RealTCPAddr().String()); err != nil {
		t.Fatal(err)
	}

	hit := &api.Hit{
		SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), TrackerSource: "web",
		Timestamp: time.Now().UTC().Truncate(time.Microsecond), Path: "/moved",
	}
	body, err := json.Marshal(NewHitMessage(hit))
	if err != nil {
		t.Fatal(err)
	}
	original := nsq.NewMessage(nsq.MessageID{1}, body)
	original.Attempts = 4
	done := make(testDelivery, 1)
	original.Delegate = done
	// Resolve to the source, then hold both writers until cleanup commits.
	writers := consumer.hitBatcher.writers
	for range cap(writers) {
		writers <- struct{}{}
	}
	err = consumer.handleHit(original)
	if err == nil {
		err = mgr.TransferSite(ctx, site.ID, to,
			database.AuditEntryParams{TeamID: from, Action: "site.transferred_out", TargetType: "site", TargetID: site.ID.String(), Outcome: "success"},
			database.AuditEntryParams{TeamID: to, Action: "site.transferred_in", TargetType: "site", TargetID: site.ID.String(), Outcome: "success"},
		)
	}
	for range cap(writers) {
		<-writers
	}
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("source did not finish after deferral")
	}
	expectedID := uuid.NewSHA1(site.ID, []byte("hit:"+string(original.ID[:])))
	for _, attempt := range []uint16{4, 5} {
		select {
		case m := <-delivered:
			var got api.Hit
			if m.Attempts != attempt || m.Timestamp != original.Timestamp || decodeMessage(m.Body, &got) != nil ||
				got.ID != expectedID || !got.Timestamp.Equal(hit.Timestamp) || got.TrackerSource != hit.TrackerSource {
				t.Fatalf("incorrect deferred delivery on attempt %d: attempts=%d, hit=%+v", attempt, m.Attempts, got)
			}
			if attempt == 5 {
				retry := nsq.NewMessage(m.ID, m.Body)
				retry.Attempts = attempt
				if err := deliverAndWait(consumer.handleHit, retry); err != nil {
					t.Fatal(err)
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("missing deferred attempt %d", attempt)
		}
	}
	dest, err := mgr.ForTenant(ctx, to)
	if err != nil {
		t.Fatal(err)
	}
	for db, want := range map[*database.Store]int{store: 0, dest: 1} {
		var got int
		if err := db.DB().QueryRowContext(ctx, "SELECT count(*) FROM hits WHERE id = ?", expectedID).Scan(&got); err != nil || got != want {
			t.Fatalf("hit count = %d, want %d: %v", got, want, err)
		}
	}
}

var errRequeued = errors.New("message requeued")

type testDelivery chan error

func (d testDelivery) OnFinish(*nsq.Message)                       { d <- nil }
func (d testDelivery) OnRequeue(*nsq.Message, time.Duration, bool) { d <- errRequeued }
func (d testDelivery) OnTouch(*nsq.Message)                        {}

func deliverAndWait(handler nsq.HandlerFunc, msg *nsq.Message) error {
	done := make(testDelivery, 1)
	msg.Delegate = done
	if err := handler(msg); err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		return errors.New("missing queue response")
	}
}

// DeliverForTest lets external tests exercise the real handlers without a broker.
func (c *Consumer) DeliverForTest(topic string, sequence byte, body []byte) error {
	msg := nsq.NewMessage(nsq.MessageID{}, body)
	msg.ID[0] = sequence
	msg.Attempts = 1
	switch topic {
	case "hits":
		return deliverAndWait(c.handleHit, msg)
	case "events":
		return deliverAndWait(c.handleEvent, msg)
	default:
		return errors.New("unexpected test topic")
	}
}

func setupConsumerStore(t *testing.T) *database.Store {
	t.Helper()
	store := testdb.Shared(t)
	return store
}
