package webhookdispatcher

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/testutil/testdb"
	"hitkeep/webhooks"
)

type failingProducer struct {
	publishes int
}

func (p *failingProducer) Publish(topic string, body []byte) error {
	p.publishes++
	if topic != Topic || len(body) == 0 {
		return errors.New("unexpected publish")
	}
	return errors.New("nsq unavailable")
}

func TestEmitterPersistsBeforePublishingAndIgnoresProducerFailure(t *testing.T) {
	store, _, site := setupDispatcherStore(t)
	defer store.Close()
	if _, _, err := store.CreateWebhook(context.Background(), &site.ID, api.WebhookInput{
		Name: "Ops", URL: "https://ops.example/hook", Enabled: true, Events: []string{webhooks.EventGoalCreated},
	}); err != nil {
		t.Fatalf("create webhook: %v", err)
	}

	producer := &failingProducer{}
	emitter := NewEmitter(store, producer, "2.10.2", testLogger())
	emission, err := emitter.Emit(context.Background(), webhooks.Event{
		Type:   webhooks.EventGoalCreated,
		SiteID: &site.ID,
		Data:   webhooks.GoalData{Site: webhooks.Reference{ID: site.ID}, Goal: webhooks.Goal{ID: uuid.New()}},
	})
	if err != nil {
		t.Fatalf("producer failure must not fail emission: %v", err)
	}
	if emission.EventID.String() == "00000000-0000-0000-0000-000000000000" || len(emission.DeliveryIDs) != 1 {
		t.Fatalf("unexpected emission: %+v", emission)
	}
	if producer.publishes != 1 {
		t.Fatalf("expected one best-effort publish, got %d", producer.publishes)
	}
	due, err := store.ListDueWebhookDeliveryJobs(context.Background(), time.Now().UTC().Add(time.Minute), 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("delivery intent must remain durable, due=%+v err=%v", due, err)
	}
	dispatchable, err := store.ListDispatchableWebhookDeliveryJobs(context.Background(), time.Now().UTC().Add(time.Minute), time.Now().UTC(), 10)
	if err != nil || len(dispatchable) != 1 {
		t.Fatalf("failed publish must release its queue marker, dispatchable=%+v err=%v", dispatchable, err)
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func setupDispatcherStore(t *testing.T) (*database.Store, string, api.Site) {
	t.Helper()
	store := testdb.Shared(t)
	userID, err := store.CreateUser(context.Background(), "dispatcher@example.test", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(context.Background(), userID, "dispatcher.example.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	return store, userID.String(), *site
}
