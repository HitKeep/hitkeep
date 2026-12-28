package hitkeepcmd

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nsqio/go-nsq"
	"github.com/nsqio/nsq/nsqd"

	"hitkeep/config"
	"hitkeep/ingest"
)

func TestValidateLiveDatabasePathsRejectsS3(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		conf config.Config
	}{
		{name: "control", conf: config.Config{DBPath: "s3://bucket/hitkeep.db", DataPath: "data"}},
		{name: "tenant data", conf: config.Config{DBPath: "hitkeep.db", DataPath: "s3://bucket/data"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLiveDatabasePaths(&tc.conf)
			if err == nil || !strings.Contains(err.Error(), "HITKEEP_BACKUP_PATH") {
				t.Fatalf("expected remote live database path to be rejected, got %v", err)
			}
		})
	}
	if err := validateLiveDatabasePaths(&config.Config{DBPath: "hitkeep.db", DataPath: "data"}); err != nil {
		t.Fatalf("expected local live database paths to be accepted: %v", err)
	}
}

func TestBlockedLeaderShutdownHonorsDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var buf bytes.Buffer
	blocked := make(chan struct{})
	defer close(blocked)
	stopWithinDeadline(ctx, slog.New(slog.NewTextHandler(&buf, nil)), func() { <-blocked })
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatal("expected a warning when the stop deadline expires")
	}
}

func TestEmbeddedPublishDrainsThroughTCPConsumer(t *testing.T) {
	opts := nsqd.NewOptions()
	opts.DataPath = t.TempDir()
	opts.TCPAddress, opts.HTTPAddress = "127.0.0.1:0", "127.0.0.1:0"
	opts.MemQueueSize = 0 // Exercise the disk queue when memory is full.
	opts.MaxMsgSize = 4
	broker, err := nsqd.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.Exit)
	go func() {
		if err := broker.Main(); err != nil {
			t.Errorf("serve NSQ: %v", err)
		}
	}()
	p := &ingest.EmbeddedProducer{Broker: broker, MaxMsgSize: opts.MaxMsgSize}
	for _, tc := range []struct{ topic, body string }{{"bad topic", "hit"}, {"hits", ""}, {"hits", "large"}} {
		if err := p.Publish(tc.topic, []byte(tc.body)); err == nil {
			t.Fatalf("accepted invalid publish %+v", tc)
		}
	}

	c, err := nsq.NewConsumer("hits", "db-writer", nsq.NewConfig())
	if err != nil {
		t.Fatal(err)
	}
	c.SetLogger(nil, nsq.LogLevelError)
	var first nsq.MessageID
	delivered := make(chan *nsq.Message, 1)
	c.AddHandler(nsq.HandlerFunc(func(m *nsq.Message) error {
		if m.Attempts == 1 {
			first = m.ID
			m.RequeueWithoutBackoff(0)
		} else {
			delivered <- m
		}
		return nil
	}))
	t.Cleanup(c.Stop)
	if err := c.ConnectToNSQD(broker.RealTCPAddr().String()); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish("hits", []byte("body")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case m := <-delivered:
		if m.ID != first || m.Attempts != 2 || string(m.Body) != "body" {
			t.Fatal("redelivery changed the message")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	drainNSQ(ctx, broker, slog.Default())
	if ctx.Err() != nil {
		t.Fatal("queue did not drain")
	}
	c.Stop()
	<-c.StopChan
	broker.Exit()
	if !errors.Is(p.Ping(), context.Canceled) || p.Publish("hits", []byte("body")) == nil {
		t.Fatal("closed broker reported ready or accepted a publish")
	}
}

func TestNSQDrainWaitsForWriterHandoff(t *testing.T) {
	for _, name := range []string{"hits", "events", "web_vitals"} {
		ch := nsqd.ChannelStats{ChannelName: "db-writer", ClientCount: 1, MessageCount: 2}
		stats := nsqd.Stats{Topics: []nsqd.TopicStats{{TopicName: name, MessageCount: 3, Channels: []nsqd.ChannelStats{ch}}}}
		var state nsqDrainState
		check := func(want int64, done bool) {
			t.Helper()
			if pending, drained := state.sample(stats); pending != want || drained != done {
				t.Fatalf("%s pending=%d drained=%t, want %d %t", name, pending, drained, want, done)
			}
		}
		// No visible depth during a slow transfer. Stopping here sets RDY=0.
		check(0, false)
		check(0, false)
		writer := &stats.Topics[0].Channels[0]
		writer.MessageCount++
		writer.InFlightCount = 1
		check(1, false)
		writer.InFlightCount = 0
		check(0, false)
		check(0, true)

		// A recreated channel can retain a permanent counter difference.
		state = nsqDrainState{}
		writer.MessageCount = 0
		for range 5 {
			check(0, false)
		}
		check(0, true)
	}
}
