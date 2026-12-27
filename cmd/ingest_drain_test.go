package hitkeepcmd

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nsqio/nsq/nsqd"

	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/ingest"
	ingesthttp "hitkeep/server/ingest"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

const drainSampleSize = 3

// An HTTP 202 alone does not prove queue admission (excluded requests can
// also return 202). The child checks both and only submits persisted types.
// A fresh process reopens the same database, never the temporary broker.
func TestAcceptedIngestAcrossShutdown(t *testing.T) {
	for _, mode := range []string{"clean", "deadline", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "control.db")
			store := testdb.SharedAt(t, path)
			owner, err := store.CreateUser(t.Context(), "synthetic@example.test", "hash")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.CreateSite(t.Context(), owner, "drain.example"); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIngestDrainChild$")
			child.Env = append(os.Environ(), "HITKEEP_TEST_DRAIN_MODE="+mode, "HITKEEP_TEST_DRAIN_DIR="+dir)
			output, err := child.CombinedOutput()
			if err != nil || !bytes.Contains(output, []byte("confirmed admission")) {
				t.Fatalf("drain child failed: %v, %s", err, output)
			}
			reopened, err := database.OpenMigratedStore(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			// The parent starts with no access to the child's queue. Check
			// identities in storage, including duplicates that totals can hide.
			for _, source := range []struct{ topic, query string }{
				{"hits", "SELECT path FROM hits"},
				{"events", "SELECT name FROM events"},
				{"web_vitals", "SELECT path FROM web_vitals"},
			} {
				seen := make(map[string]int)
				if err := reopened.QueryList(t.Context(), source.query, func(rows *sql.Rows) error {
					var key string
					if err := rows.Scan(&key); err != nil {
						return err
					}
					seen[strings.TrimPrefix(key, "/")]++
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				once, missing, duplicates := 0, 0, 0
				for i := range drainSampleSize {
					key := fmt.Sprintf("request-%d", i)
					switch count := seen[key]; count {
					case 0:
						missing++
					case 1:
						once++
					default:
						duplicates += count - 1
					}
					delete(seen, key)
				}
				t.Logf("DRAIN_MEASURE mode=%s type=%s accepted=%d once=%d missing=%d duplicate_rows=%d", mode, source.topic, drainSampleSize, once, missing, duplicates)
				if len(seen) > 0 || duplicates > 0 || (mode == "clean" && missing > 0) || (mode != "clean" && missing != drainSampleSize) {
					t.Fatal("unexpected persistence across shutdown")
				}
			}
		})
	}
}

func TestIngestDrainChild(t *testing.T) {
	mode, dir := os.Getenv("HITKEEP_TEST_DRAIN_MODE"), os.Getenv("HITKEEP_TEST_DRAIN_DIR")
	if dir == "" || (mode != "clean" && mode != "deadline" && mode != "interrupted") {
		t.Skip("run by TestAcceptedIngestAcrossShutdown")
	}
	store, err := database.OpenMigratedStore(t.Context(), filepath.Join(dir, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	mgr := database.NewTenantStoreManager(store, dir, database.WithTenantDataPlane(false))
	defer mgr.Close()
	opts := nsqd.NewOptions()
	opts.DataPath = filepath.Join(dir, "temporary-broker")
	if err := os.Mkdir(opts.DataPath, 0o700); err != nil {
		t.Fatal(err)
	}
	opts.TCPAddress, opts.HTTPAddress = "127.0.0.1:0", "127.0.0.1:0"
	opts.MaxRdyCount = ingest.HitMaxInFlight
	broker, err := nsqd.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Exit()
	go func() {
		if err := broker.Main(); err != nil {
			t.Errorf("serve test broker: %v", err)
		}
	}()
	producer := &ingest.EmbeddedProducer{Broker: broker, MaxMsgSize: opts.MaxMsgSize}
	mux := http.NewServeMux()
	ingesthttp.Register(mux, &shared.Context{
		Store: store, TenantStores: mgr, Producer: producer, Config: &config.Config{}, SystemCounters: &database.SystemCounter{},
	})
	for i := range drainSampleSize {
		key := fmt.Sprintf("request-%d", i)
		session, page := uuid.New(), uuid.New()
		for _, request := range []struct{ endpoint, body string }{
			{"/ingest", fmt.Sprintf(`{"path":"/%s","session_id":"%s","page_id":"%s"}`, key, session, page)},
			{"/ingest/event", fmt.Sprintf(`{"n":"%s","sid":"%s"}`, key, session)},
			{"/ingest/web-vitals", fmt.Sprintf(`{"p":"/%s","sid":"%s","pid":"%s","n":"LCP","v":1500}`, key, session, page)},
		} {
			req := httptest.NewRequest(http.MethodPost, request.endpoint, strings.NewReader(request.body))
			req.Header.Set("Origin", "https://drain.example")
			req.Header.Set("User-Agent", "ExampleBrowser/1")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("%s status %d", request.endpoint, rec.Code)
			}
		}
	}
	for _, topic := range []string{"hits", "events", "web_vitals"} {
		stats := broker.GetStats(topic, "", false)
		if len(stats.Topics) != 1 || stats.Topics[0].MessageCount != drainSampleSize {
			t.Fatalf("unexpected broker admission for %s", topic)
		}
	}

	// Hold the only database connection so no handler can commit until
	// released. In the two failure scenarios the child exits while held.
	store.DB().SetMaxOpenConns(1)
	held, err := store.DB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	consumer := ingest.NewConsumer(mgr, logger, slog.LevelError, nil)
	consumer.SetEmbeddedProducer(producer)
	defer consumer.Stop()
	defer held.Close()
	if err := consumer.Connect(broker.RealTCPAddr().String()); err != nil {
		t.Fatal(err)
	}
	fmt.Println("confirmed admission")
	switch mode {
	case "interrupted":
		os.Exit(0)
	case "deadline":
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		drainNSQ(ctx, broker, logger)
		expired := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		if !expired {
			t.Fatal("drain returned while the database was blocked")
		}
		os.Exit(0)
	case "clean":
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		released := make(chan error, 1)
		time.AfterFunc(100*time.Millisecond, func() { released <- held.Close() })
		drainNSQ(ctx, broker, logger)
		if err := <-released; err != nil || ctx.Err() != nil {
			t.Fatalf("clean drain: release=%v timeout=%v", err, ctx.Err())
		}
	}
}
