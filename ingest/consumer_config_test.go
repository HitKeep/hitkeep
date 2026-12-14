package ingest

import "testing"

func TestIngestConsumerAllowsBatchPersistenceBeforeRedelivery(t *testing.T) {
	cfg := newIngestConsumerConfig()
	if cfg.MaxInFlight < ingestBatchSize {
		t.Fatalf("in-flight limit %d cannot fill a batch of %d", cfg.MaxInFlight, ingestBatchSize)
	}
	if cfg.MsgTimeout <= ingestBatchFlushInterval+ingestPersistTimeout {
		t.Fatalf("message timeout %s can expire during a batch flush and persist", cfg.MsgTimeout)
	}
	if cfg.MaxAttempts < 2 || cfg.DefaultRequeueDelay <= 0 || cfg.DefaultRequeueDelay >= cfg.MsgTimeout {
		t.Fatalf("expected bounded retries before a full timeout, got attempts=%d delay=%s timeout=%s",
			cfg.MaxAttempts, cfg.DefaultRequeueDelay, cfg.MsgTimeout)
	}
}
