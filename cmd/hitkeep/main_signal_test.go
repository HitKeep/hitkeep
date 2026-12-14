package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/webhooks"
)

func TestProductionMainSignalCancelsRunningApplication(t *testing.T) {
	if os.Getenv("HITKEEP_PRODUCTION_SIGNAL_SUBPROCESS") == "1" {
		os.Args = append([]string{"hitkeep"}, strings.Fields(os.Getenv("HITKEEP_PRODUCTION_SIGNAL_ARGS"))...)
		main()
		return
	}

	var deliveries atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		deliveries.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer endpoint.Close()
	dbPath, dataPath := prepareSplitCompleteSignalDatabase(t, endpoint.URL)

	for _, signal := range []struct {
		name string
		sig  os.Signal
		args string
	}{
		{name: "SIGINT", sig: os.Interrupt},
		{name: "SIGTERM", sig: syscall.SIGTERM},
		// 2.x still starts the server for "help"; it must honor signals too.
		{name: "help SIGTERM", sig: syscall.SIGTERM, args: "help"},
	} {
		t.Run(signal.name, func(t *testing.T) {
			addr := testSignalAddress(t)
			command := exec.Command(os.Args[0], "-test.run=^TestProductionMainSignalCancelsRunningApplication$")
			command.Env = append(os.Environ(),
				"HITKEEP_PRODUCTION_SIGNAL_SUBPROCESS=1",
				"HITKEEP_PRODUCTION_SIGNAL_ARGS="+signal.args,
				"HITKEEP_HTTP_ADDR="+addr,
				"HITKEEP_BIND_ADDR="+testSignalAddress(t),
				"HITKEEP_NSQ_TCP_ADDRESS="+testSignalAddress(t),
				"HITKEEP_NSQ_HTTP_ADDRESS="+testSignalAddress(t),
				"HITKEEP_DB_PATH="+dbPath,
				"HITKEEP_DATA_PATH="+dataPath,
				"HITKEEP_DB_COMPACT_ON_START=false",
				"HITKEEP_WEBHOOK_ALLOW_DEVELOPMENT_TARGETS=true",
			)
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr lockedBuffer
			command.Stderr = &stderr
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}

			drained := make(chan error, 1)
			drainComplete := false
			waited := false
			defer func() {
				if waited {
					return
				}
				_ = command.Process.Kill()
				if !drainComplete {
					_ = stdout.Close()
					<-drained
				}
				_ = command.Wait()
			}()

			ready := make(chan error, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				var logs []string
				readySent := false
				for scanner.Scan() {
					line := scanner.Text()
					logs = append(logs, line)
					if !readySent && strings.Contains(line, `"msg":"Application is running. Press Ctrl+C to exit."`) {
						ready <- nil
						readySent = true
					}
				}
				if !readySent {
					ready <- fmt.Errorf("application readiness log not found: %v; logs: %s", scanner.Err(), strings.Join(logs, "\n"))
				}
				for _, line := range logs {
					if strings.Contains(line, `"level":"ERROR"`) && strings.Contains(line, "calldepth") {
						drained <- fmt.Errorf("unexpected NSQ shutdown error: %s", line)
						return
					}
				}
				drained <- scanner.Err()
			}()

			readyTimer := time.NewTimer(120 * time.Second)
			defer readyTimer.Stop()
			select {
			case err := <-ready:
				if err != nil {
					t.Fatalf("production application did not become ready: %v; stderr: %s", err, stderr.String())
				}
			case <-readyTimer.C:
				t.Fatalf("timed out waiting for production application readiness; stderr: %s", stderr.String())
			}

			path := "/" + strings.ReplaceAll(signal.name, " ", "-")
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/ingest", strings.NewReader(`{"path":"`+path+`"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", "https://shutdown.example.com")
			req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/537.36 Chrome/138.0.0.0 Safari/537.36")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("ingest status = %d", resp.StatusCode)
			}
			if err := command.Process.Signal(signal.sig); err != nil {
				t.Fatal(err)
			}
			drainTimer := time.NewTimer(15 * time.Second)
			defer drainTimer.Stop()
			select {
			case err := <-drained:
				drainComplete = true
				if err != nil {
					t.Fatalf("production application stdout drain = %v; stderr: %s", err, stderr.String())
				}
			case <-drainTimer.C:
				_ = command.Process.Kill()
				_ = stdout.Close()
				<-drained
				drainComplete = true
				t.Fatalf("production application stdout did not drain after %s; stderr: %s", signal.name, stderr.String())
			}
			if err := command.Wait(); err != nil {
				waited = true
				t.Fatalf("production application exit = %v, want graceful exit; stderr: %s", err, stderr.String())
			}
			waited = true

			if signal.name == "SIGTERM" && deliveries.Load() != 1 {
				t.Fatalf("expected one goal conversion webhook before exit, got %d", deliveries.Load())
			}
			files, err := filepath.Glob(filepath.Join(dataPath, "tenants", "*", "hitkeep.db"))
			if err != nil || len(files) != 1 {
				t.Fatalf("expected a single tenant database: %v, %v", files, err)
			}
			store := database.NewStore(files[0])
			if err := store.Connect(); err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			var count int
			if err := store.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM hits WHERE path = ?", path).Scan(&count); err != nil || count != 1 {
				t.Fatalf("accepted hits after shutdown = %d: %v", count, err)
			}
		})
	}
}

// prepareSplitCompleteSignalDatabase keeps this test focused on full application readiness and signal shutdown; default-tenant migration has dedicated acceptance coverage.
func prepareSplitCompleteSignalDatabase(t *testing.T, endpoint string) (string, string) {
	t.Helper()

	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "hitkeep.db")
	dataPath := filepath.Join(root, "data")
	store, err := database.OpenDefaultSplitControlStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("open default split control store: %v", err)
	}
	user, err := store.CreateUser(ctx, "test@shutdown.example.com", "test")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "shutdown.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateGoal(ctx, &api.Goal{
		ID: uuid.New(), SiteID: site.ID, Name: "Shutdown", Type: "path", Value: "/SIGTERM", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateWebhook(ctx, &site.ID, api.WebhookInput{
		Name: "Local shutdown receiver", URL: endpoint, Enabled: true, Events: []string{webhooks.EventGoalConverted},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close default split control store: %v", err)
	}
	if err := database.RunDefaultTenantSplit(ctx, dbPath, dataPath); err != nil {
		t.Fatalf("prepare split-complete signal database: %v", err)
	}
	return dbPath, dataPath
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buffer.Write(data)
}

func (buffer *lockedBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buffer.String()
}

func testSignalAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}
