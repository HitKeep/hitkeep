package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/nsqio/go-nsq"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/hklog"
	"hitkeep/realtime"
	"hitkeep/webhooks"
)

type ingestEnvelope[T any] struct {
	value          T
	needsDedup     bool
	boundTimestamp bool
}

func partitionIngestSplit[T any](items []ingestEnvelope[T]) (fresh, dedup []T, boundTimestamp bool) {
	boundTimestamp = true
	for _, item := range items {
		if item.needsDedup {
			dedup = append(dedup, item.value)
			if !item.boundTimestamp {
				boundTimestamp = false
			}
		} else {
			fresh = append(fresh, item.value)
		}
	}
	return fresh, dedup, boundTimestamp
}

func partitionIngestBatch[T any](items []ingestEnvelope[T]) (all, fresh, dedup []T, boundTimestamp bool) {
	all = make([]T, len(items))
	hasDedup := false
	for i, item := range items {
		all[i] = item.value
		hasDedup = hasDedup || item.needsDedup
	}
	if !hasDedup {
		return all, all, nil, true
	}
	fresh, dedup, boundTimestamp = partitionIngestSplit(items)
	return all, fresh, dedup, boundTimestamp
}

type Consumer struct {
	tenantMgr           *database.TenantStoreManager
	producer            *EmbeddedProducer
	hitsConsumer        *nsq.Consumer
	eventConsumer       *nsq.Consumer
	vitalConsumer       *nsq.Consumer
	visibleTimeConsumer *nsq.Consumer
	hitBatcher          *storeBatcher[ingestEnvelope[*api.Hit]]
	eventBatcher        *storeBatcher[ingestEnvelope[*api.Event]]
	vitalBatcher        *storeBatcher[ingestEnvelope[*api.WebVital]]
	visibleTimeBatcher  *storeBatcher[*visibleTimeDelivery]
	realtime            *realtime.Broker
	logger              *slog.Logger
	logLevel            slog.Level
	webhookEmitter      webhooks.EventEmitter
}

func NewConsumer(tenantMgr *database.TenantStoreManager, logger *slog.Logger, level slog.Level, realtimeBroker *realtime.Broker) *Consumer {
	if logger == nil {
		panic("ingest: logger is required")
	}
	consumer := &Consumer{
		tenantMgr: tenantMgr,
		logger:    logger,
		logLevel:  level,
		realtime:  realtimeBroker,
	}
	consumer.hitBatcher = newStoreBatcher("hit", logger, hitBatchSize, ingestBatchFlushInterval, ingestPersistTimeout, func(store *database.Store, ctx context.Context, items []ingestEnvelope[*api.Hit]) error {
		hits, fresh, dedup, boundTS := partitionIngestBatch(items)
		created, err := store.CreateHitsBulkIngest(ctx, fresh, dedup, boundTS)
		if err != nil {
			return err
		}
		if len(created) > 0 {
			control := store
			if consumer.tenantMgr != nil {
				control = consumer.tenantMgr.Control()
			}
			if err := control.RecordFirstHitCloudConversions(ctx, created); err != nil {
				logger.Warn("Failed to record first-hit conversion on control store", "count", len(created), "error", err)
			}
			consumer.publishHitsChanged(created)
		}
		return consumer.emitHitGoalConversions(ctx, store, hits)
	})
	consumer.eventBatcher = newStoreBatcher("event", logger, ingestBatchSize, ingestBatchFlushInterval, ingestPersistTimeout, func(store *database.Store, ctx context.Context, items []ingestEnvelope[*api.Event]) error {
		events, fresh, dedup, boundTS := partitionIngestBatch(items)
		created, err := store.CreateEventsBulkIngest(ctx, fresh, dedup, boundTS)
		if err != nil {
			return err
		}
		if len(created) > 0 {
			consumer.publishEventsChanged(created)
		}
		return consumer.emitEventGoalConversions(ctx, store, events)
	})
	consumer.vitalBatcher = newStoreBatcher("web_vital", logger, ingestBatchSize, ingestBatchFlushInterval, ingestPersistTimeout, func(store *database.Store, ctx context.Context, items []ingestEnvelope[*api.WebVital]) error {
		fresh, dedup, boundTS := partitionIngestSplit(items)
		created, err := store.CreateWebVitalsBulkIngest(ctx, fresh, dedup, boundTS)
		if err != nil {
			return err
		}
		consumer.publishWebVitalsChanged(created)
		return nil
	})
	consumer.hitBatcher.tenantMgr = tenantMgr
	consumer.eventBatcher.tenantMgr = tenantMgr
	consumer.vitalBatcher.tenantMgr = tenantMgr
	consumer.visibleTimeBatcher = newStoreBatcher("page_visible_time", logger, ingestBatchSize, ingestBatchFlushInterval, ingestPersistTimeout, consumer.writeVisibleTimeBatch)
	return consumer
}

// SetEmbeddedProducer allows a site transfer to defer a delivery in place
// without counting the transfer as a failed persistence attempt.
func (c *Consumer) SetEmbeddedProducer(producer *EmbeddedProducer) {
	c.producer = producer
}

func (c *Consumer) SetWebhookEmitter(emitter webhooks.EventEmitter) {
	c.webhookEmitter = emitter
}

func (c *Consumer) emitHitGoalConversions(ctx context.Context, store *database.Store, hits []*api.Hit) error {
	return emitGoalConversionSources(ctx, c, store, "hit", hits, func(hit *api.Hit) goalConversionSource {
		return goalConversionSource{hit: hit, id: hit.ID, siteID: hit.SiteID, sourceType: "path", value: hit.Path, occurredAt: hit.Timestamp}
	})
}

func (c *Consumer) emitEventGoalConversions(ctx context.Context, store *database.Store, events []*api.Event) error {
	return emitGoalConversionSources(ctx, c, store, "event", events, func(event *api.Event) goalConversionSource {
		return goalConversionSource{event: event, id: event.ID, siteID: event.SiteID, sourceType: "event", value: event.Name, occurredAt: event.Timestamp}
	})
}

type goalConversionSource struct {
	hit        *api.Hit
	event      *api.Event
	id         uuid.UUID
	siteID     uuid.UUID
	sourceType string
	value      string
	occurredAt time.Time
}

func emitGoalConversionSources[T any](ctx context.Context, c *Consumer, store *database.Store, sourceLabel string, items []*T, sourceOf func(*T) goalConversionSource) error {
	if c.webhookEmitter == nil {
		return nil
	}
	bySite := make(map[uuid.UUID][]api.Goal)
	var conversionEvents []webhooks.Event
	for _, item := range items {
		if item == nil {
			continue
		}
		source := sourceOf(item)
		goals, ok := bySite[source.siteID]
		if !ok {
			if !c.hasGoalConversionSubscribers(ctx, source.siteID) {
				bySite[source.siteID] = nil
				continue
			}
			var err error
			goals, err = store.GetGoals(ctx, source.siteID)
			if err != nil {
				return fmt.Errorf("load goals for %s webhook conversion: %w", sourceLabel, err)
			}
			bySite[source.siteID] = goals
		}
		if len(goals) == 0 {
			continue
		}
		conversionEvents = append(conversionEvents, goalConversionEvents(goals, source)...)
	}
	return c.emitGoalConversions(ctx, conversionEvents)
}

func (c *Consumer) emitGoalConversions(ctx context.Context, events []webhooks.Event) error {
	if len(events) == 0 {
		return nil
	}
	if emitter, ok := c.webhookEmitter.(webhooks.BatchEventEmitter); ok {
		if _, err := emitter.EmitBatch(ctx, events); err != nil {
			return fmt.Errorf("persist goal conversion webhook batch: %w", err)
		}
		return nil
	}
	for _, event := range events {
		if _, err := c.webhookEmitter.Emit(ctx, event); err != nil {
			return fmt.Errorf("persist goal conversion webhook event %s: %w", event.ID, err)
		}
	}
	return nil
}

func (c *Consumer) hasGoalConversionSubscribers(ctx context.Context, siteID uuid.UUID) bool {
	checker, ok := c.webhookEmitter.(webhooks.SubscriptionChecker)
	if !ok {
		return true
	}
	hasSubscribers, err := checker.HasSubscribers(ctx, &siteID, webhooks.EventGoalConverted)
	if err != nil {
		c.logger.Warn("Failed to check goal conversion webhook subscriptions", "error", err, "site_id", siteID)
		return true
	}
	return hasSubscribers
}

func (source goalConversionSource) snapshot() any {
	if event := source.event; event != nil {
		properties := event.Properties
		if properties == nil {
			properties = map[string]any{}
		}
		return webhooks.EventSource{Type: "event", ID: event.ID, SessionID: event.SessionID, OccurredAt: event.Timestamp.UTC(), Name: event.Name, Properties: properties}
	}
	hit := source.hit
	return webhooks.PageviewSource{
		Type: "pageview", ID: hit.ID, SessionID: hit.SessionID, OccurredAt: hit.Timestamp.UTC(), Path: hit.Path,
		Hostname: hit.Hostname, Referrer: hit.Referrer, UTMSource: hit.UTMSource, UTMMedium: hit.UTMMedium,
		UTMCampaign: hit.UTMCampaign, UTMTerm: hit.UTMTerm, UTMContent: hit.UTMContent,
	}
}

func goalConversionEvents(goals []api.Goal, source goalConversionSource) []webhooks.Event {
	var result []webhooks.Event
	for _, goal := range goals {
		if goal.SiteID != source.siteID || goal.Type != source.sourceType || goal.Value != source.value {
			continue
		}
		eventID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(source.id.String()+":"+goal.ID.String()+":"+webhooks.EventGoalConverted))
		result = append(result, webhooks.Event{
			ID: eventID, Type: webhooks.EventGoalConverted, SiteID: &source.siteID, OccurredAt: source.occurredAt.UTC(),
			Data: webhooks.ConversionData{
				Site: webhooks.Reference{ID: source.siteID}, Goal: webhooks.GoalSnapshot(goal), Source: source.snapshot(),
			},
		})
	}
	return result
}

// Allow for routing, waiting for a writer and persistence before redelivery.
// Retry transient failures promptly instead of using the 90s go-nsq default.
func newIngestConsumerConfig() *nsq.Config {
	config := nsq.NewConfig()
	config.MaxInFlight = ingestConsumerConcurrency
	config.MsgTimeout = 30 * time.Second
	config.MaxAttempts = 5
	config.DefaultRequeueDelay = 5 * time.Second
	return config
}

func (c *Consumer) Connect(addr string) error {
	// Hits Consumer
	hitConfig := newIngestConsumerConfig()
	hitConfig.MaxInFlight = HitMaxInFlight
	hitsConsumer, err := nsq.NewConsumer("hits", "db-writer", hitConfig)
	if err != nil {
		return err
	}
	hitsConsumer.SetLogger(hklog.GoNSQLogger{Logger: c.logger}, hklog.NSQGoLevel(c.logLevel))
	hitsConsumer.AddConcurrentHandlers(nsq.HandlerFunc(c.handleHit), ingestConsumerConcurrency)
	if err := hitsConsumer.ConnectToNSQD(addr); err != nil {
		return err
	}
	c.hitsConsumer = hitsConsumer

	// Events Consumer
	eventConsumer, err := nsq.NewConsumer("events", "db-writer", newIngestConsumerConfig())
	if err != nil {
		return err
	}
	eventConsumer.SetLogger(hklog.GoNSQLogger{Logger: c.logger}, hklog.NSQGoLevel(c.logLevel))
	eventConsumer.AddConcurrentHandlers(nsq.HandlerFunc(c.handleEvent), ingestConsumerConcurrency)
	if err := eventConsumer.ConnectToNSQD(addr); err != nil {
		return err
	}
	c.eventConsumer = eventConsumer

	vitalConsumer, err := nsq.NewConsumer("web_vitals", "db-writer", newIngestConsumerConfig())
	if err != nil {
		return err
	}
	vitalConsumer.SetLogger(hklog.GoNSQLogger{Logger: c.logger}, hklog.NSQGoLevel(c.logLevel))
	vitalConsumer.AddConcurrentHandlers(nsq.HandlerFunc(c.handleWebVital), ingestConsumerConcurrency)
	if err := vitalConsumer.ConnectToNSQD(addr); err != nil {
		return err
	}
	c.vitalConsumer = vitalConsumer

	visibleTimeConfig := newIngestConsumerConfig()
	visibleTimeConfig.MaxAttempts = visibleTimeAttempts
	visibleTimeConsumer, err := nsq.NewConsumer(VisibleTimeTopic, visibleTimeChannel, visibleTimeConfig)
	if err != nil {
		return err
	}
	visibleTimeConsumer.SetLogger(hklog.GoNSQLogger{Logger: c.logger}, hklog.NSQGoLevel(c.logLevel))
	visibleTimeConsumer.AddConcurrentHandlers(nsq.HandlerFunc(c.handleVisibleTime), ingestConsumerConcurrency)
	if err := visibleTimeConsumer.ConnectToNSQD(addr); err != nil {
		return err
	}
	c.visibleTimeConsumer = visibleTimeConsumer

	return nil
}

func (c *Consumer) Stop() {
	if c.hitsConsumer != nil {
		c.hitsConsumer.Stop()
		<-c.hitsConsumer.StopChan
	}
	if c.eventConsumer != nil {
		c.eventConsumer.Stop()
		<-c.eventConsumer.StopChan
	}
	if c.vitalConsumer != nil {
		c.vitalConsumer.Stop()
		<-c.vitalConsumer.StopChan
	}
	if c.visibleTimeConsumer != nil {
		c.visibleTimeConsumer.Stop()
		<-c.visibleTimeConsumer.StopChan
	}
	if c.visibleTimeBatcher != nil {
		c.visibleTimeBatcher.Stop()
	}
	if c.hitBatcher != nil {
		c.hitBatcher.Stop()
	}
	if c.eventBatcher != nil {
		c.eventBatcher.Stop()
	}
	if c.vitalBatcher != nil {
		c.vitalBatcher.Stop()
	}
}

func (c *Consumer) handleHit(m *nsq.Message) error {
	return processMessage(m, c, c.hitBatcher, func(v *api.Hit) (uuid.UUID, *uuid.UUID, time.Time) {
		return v.SiteID, &v.ID, v.Timestamp
	}, "hit", "hits")
}

func (c *Consumer) handleEvent(m *nsq.Message) error {
	return processMessage(m, c, c.eventBatcher, func(v *api.Event) (uuid.UUID, *uuid.UUID, time.Time) {
		return v.SiteID, &v.ID, v.Timestamp
	}, "event", "events")
}

func (c *Consumer) handleWebVital(m *nsq.Message) error {
	return processMessage(m, c, c.vitalBatcher, func(v *api.WebVital) (uuid.UUID, *uuid.UUID, time.Time) {
		return v.SiteID, &v.ID, v.Timestamp
	}, "web vital", "web_vitals")
}

type siteIdentifiable interface {
	api.Hit | api.Event | api.WebVital
}

func processMessage[T siteIdentifiable](
	m *nsq.Message,
	c *Consumer,
	batcher *storeBatcher[ingestEnvelope[*T]],
	identify func(*T) (uuid.UUID, *uuid.UUID, time.Time),
	kind, topic string,
) error {
	m.DisableAutoResponse()

	var v T
	if err := decodeMessage(m.Body, &v); err != nil {
		c.logger.Error("Failed to unmarshal "+kind+" from NSQ", "error", err, "body_bytes", len(m.Body))
		m.Finish()
		return nil
	}

	siteID, id, wireTS := identify(&v)
	hadCallerID := *id != uuid.Nil
	// NSQ redelivers the original bytes even when the previous attempt committed.
	// First-attempt NSQ messages without an explicit caller ID (m.Attempts == 1)
	// skip the unindexed DuckDB existence scan while still carrying a stable SHA1
	// ID so any later redelivery (m.Attempts > 1) deduplicates cleanly.
	if !hadCallerID {
		*id = uuid.NewSHA1(siteID, []byte(kind+":"+string(m.ID[:])))
	}
	needsDedup := hadCallerID || m.Attempts != 1
	boundTimestamp := !hadCallerID && !wireTS.IsZero()

	complete := func(err error) {
		if err == nil {
			m.Finish()
			return
		}
		if errors.Is(err, database.ErrIngestRouteChanged) && c.producer != nil {
			if err := c.producer.deferTransfer(topic, m, &v); err == nil {
				m.Finish()
				return
			} else {
				c.logger.Error("Failed to defer delivery during site transfer", "error", err, "site_id", siteID)
			}
		}
		m.Requeue(-1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	store, err := c.resolveStore(ctx, siteID)
	cancel()
	if err != nil {
		if !errors.Is(err, database.ErrIngestRouteChanged) {
			c.logger.Error("Failed to resolve tenant store for "+kind, "error", err, "site_id", siteID)
		}
		complete(err)
		return nil
	}

	err = batcher.enqueue(batchItem[ingestEnvelope[*T]]{
		value: ingestEnvelope[*T]{
			value:          &v,
			needsDedup:     needsDedup,
			boundTimestamp: boundTimestamp,
		},
		store:    store,
		siteID:   siteID,
		complete: complete,
	})
	if err != nil {
		c.logger.Error("Failed to enqueue "+kind+" for batched persistence", "error", err, "site_id", siteID)
		m.Requeue(-1)
	}
	return nil
}

func (c *Consumer) resolveStore(ctx context.Context, siteID uuid.UUID) (*database.Store, error) {
	store, _, err := c.tenantMgr.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return nil, fmt.Errorf("resolve analytics store for site %s: %w", siteID, err)
	}
	return store, nil
}

func (c *Consumer) publishHitsChanged(hits []*api.Hit) {
	if c.realtime == nil {
		return
	}
	bySite := map[uuid.UUID]siteChange{}
	for _, hit := range hits {
		if hit == nil {
			continue
		}
		change := bySite[hit.SiteID]
		change.count++
		change.noteTimestamp(hit.Timestamp)
		bySite[hit.SiteID] = change
	}
	for siteID, change := range bySite {
		c.realtime.Publish(realtime.Event{
			SiteID:      siteID,
			Kinds:       []string{realtime.KindHits},
			ChangedAt:   time.Now().UTC(),
			BucketStart: change.bucketStart(),
			Counts:      map[string]int{realtime.KindHits: change.count},
		})
	}
}

func (c *Consumer) publishEventsChanged(events []*api.Event) {
	if c.realtime == nil {
		return
	}
	bySite := map[uuid.UUID]siteEventChange{}
	for _, event := range events {
		if event == nil {
			continue
		}
		change := bySite[event.SiteID]
		change.count++
		change.noteTimestamp(event.Timestamp)
		if isEcommerceEvent(event.Name) {
			change.ecommerceCount++
		}
		bySite[event.SiteID] = change
	}
	for siteID, change := range bySite {
		kinds := []string{realtime.KindEvents}
		counts := map[string]int{realtime.KindEvents: change.count}
		if change.ecommerceCount > 0 {
			kinds = append(kinds, realtime.KindEcommerce)
			counts[realtime.KindEcommerce] = change.ecommerceCount
		}
		c.realtime.Publish(realtime.Event{
			SiteID:      siteID,
			Kinds:       kinds,
			ChangedAt:   time.Now().UTC(),
			BucketStart: change.bucketStart(),
			Counts:      counts,
		})
	}
}

func (c *Consumer) publishWebVitalsChanged(vitals []*api.WebVital) {
	if c.realtime == nil {
		return
	}
	bySite := map[uuid.UUID]siteChange{}
	for _, vital := range vitals {
		if vital == nil {
			continue
		}
		change := bySite[vital.SiteID]
		change.count++
		change.noteTimestamp(vital.Timestamp)
		bySite[vital.SiteID] = change
	}
	for siteID, change := range bySite {
		c.realtime.Publish(realtime.Event{
			SiteID:      siteID,
			Kinds:       []string{realtime.KindWebVitals},
			ChangedAt:   time.Now().UTC(),
			BucketStart: change.bucketStart(),
			Counts:      map[string]int{realtime.KindWebVitals: change.count},
		})
	}
}

type siteChange struct {
	count     int
	firstTime time.Time
}

type siteEventChange struct {
	siteChange
	ecommerceCount int
}

func (c *siteChange) noteTimestamp(ts time.Time) {
	if ts.IsZero() {
		return
	}
	if c.firstTime.IsZero() || ts.Before(c.firstTime) {
		c.firstTime = ts
	}
}

func (c siteChange) bucketStart() time.Time {
	if c.firstTime.IsZero() {
		return time.Now().UTC().Truncate(time.Minute)
	}
	return c.firstTime.UTC().Truncate(time.Minute)
}

func isEcommerceEvent(name string) bool {
	switch name {
	case "purchase", "begin_checkout", "view_item", "add_to_cart", "product_viewed", "checkout_started", "order_completed":
		return true
	default:
		return false
	}
}
