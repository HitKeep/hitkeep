package ingest

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

const (
	hitBatchSize = 2048
	// Tenant stores share one DuckDB instance. Let a waiting store collect
	// more hits per transaction instead of competing on small metadata writes.
	hitStoreWriters = 2

	// HitMaxInFlight lets the broker deliver more hits while earlier
	// batches are committing across tenants. Keep the broker and consumer
	// limits in sync without increasing the size or interval of a flush.
	HitMaxInFlight = 3 * hitBatchSize

	ingestBatchSize           = 512
	ingestMaxCoalesceSize     = 2048
	ingestBatchFlushInterval  = 100 * time.Millisecond
	ingestPersistTimeout      = 10 * time.Second
	ingestConsumerConcurrency = 512
)

var errBatcherStopped = errors.New("ingest batcher stopped")

type batchItem[T any] struct {
	value    T
	store    *database.Store
	siteID   uuid.UUID
	complete func(error)
}

type storeBatcher[T any] struct {
	kind            string
	tenantMgr       *database.TenantStoreManager
	logger          *slog.Logger
	batchSize       int
	maxCoalesceSize int
	flushInterval   time.Duration
	persistTimeout  time.Duration
	persist         func(*database.Store, context.Context, []T) error

	items   chan batchItem[T]
	writers chan struct{}
	done    chan struct{}
	once    sync.Once
}

// storeFlusher serializes persistence for one DuckDB store while allowing
// different tenant stores to flush in parallel and coalescing items that arrive
// while a flush is already running.
type storeFlusher[T any] struct {
	store  *database.Store
	mu     sync.Mutex
	items  []batchItem[T]
	notify chan struct{}
}

func newStoreFlusher[T any](store *database.Store) *storeFlusher[T] {
	return &storeFlusher[T]{
		store:  store,
		notify: make(chan struct{}, 1),
	}
}

func (f *storeFlusher[T]) enqueue(group []batchItem[T]) {
	f.mu.Lock()
	f.items = append(f.items, group...)
	f.mu.Unlock()
	select {
	case f.notify <- struct{}{}:
	default:
	}
}

// take reports whether another batch is already waiting.
func (f *storeFlusher[T]) take(limit int) ([]batchItem[T], bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) <= limit {
		batch := f.items
		f.items = nil
		return batch, false
	}
	batch := make([]batchItem[T], limit)
	copy(batch, f.items[:limit])
	remaining := copy(f.items, f.items[limit:])
	clear(f.items[remaining:])
	f.items = f.items[:remaining]
	return batch, true
}

func newStoreBatcher[T any](
	kind string,
	logger *slog.Logger,
	batchSize int,
	flushInterval time.Duration,
	persistTimeout time.Duration,
	persist func(*database.Store, context.Context, []T) error,
) *storeBatcher[T] {
	maxCoalesce := max(batchSize*4, ingestMaxCoalesceSize)
	b := &storeBatcher[T]{
		kind:            kind,
		logger:          logger,
		batchSize:       batchSize,
		maxCoalesceSize: maxCoalesce,
		flushInterval:   flushInterval,
		persistTimeout:  persistTimeout,
		persist:         persist,
		items:           make(chan batchItem[T], batchSize),
		done:            make(chan struct{}),
	}
	if kind == "hit" {
		b.writers = make(chan struct{}, hitStoreWriters)
	}
	go b.run()
	return b
}

// enqueue transfers completion to the writer. NSQ keeps the message in
// flight until the writer knows whether the transaction succeeded.
func (b *storeBatcher[T]) enqueue(item batchItem[T]) error {
	select {
	case <-b.done:
		return errBatcherStopped
	default:
	}
	b.items <- item
	return nil
}

func (b *storeBatcher[T]) enqueueWithResult(item batchItem[T]) (<-chan error, error) {
	result := make(chan error, 1)
	item.complete = func(err error) { result <- err }
	if err := b.enqueue(item); err != nil {
		return nil, err
	}
	return result, nil
}

func (b *storeBatcher[T]) Stop() {
	b.once.Do(func() {
		close(b.items)
		<-b.done
	})
}

func (b *storeBatcher[T]) run() {
	defer close(b.done)

	ticker := time.NewTicker(b.flushInterval)
	defer ticker.Stop()

	flushers := make(map[*database.Store]*storeFlusher[T])
	var flusherWG sync.WaitGroup

	pending := make([]batchItem[T], 0, b.batchSize)
	for {
		select {
		case item, ok := <-b.items:
			if !ok {
				b.dispatch(pending, flushers, &flusherWG)
				for _, flusher := range flushers {
					close(flusher.notify)
				}
				flusherWG.Wait()
				return
			}
			pending = append(pending, item)
			if len(pending) < b.batchSize {
				continue
			}
		case <-ticker.C:
			if len(pending) == 0 {
				continue
			}
		}
		// enqueue copies each group into the store flusher's own slice.
		b.dispatch(pending, flushers, &flusherWG)
		clear(pending)
		pending = pending[:0]
	}
}

func (b *storeBatcher[T]) dispatch(items []batchItem[T], flushers map[*database.Store]*storeFlusher[T], wg *sync.WaitGroup) {
	if len(items) == 0 {
		return
	}

	getFlusher := func(store *database.Store) *storeFlusher[T] {
		flusher, ok := flushers[store]
		if ok {
			return flusher
		}
		flusher = newStoreFlusher[T](store)
		flushers[store] = flusher
		wg.Go(func() {
			for range flusher.notify {
				for more := true; more; {
					more = b.flushPending(flusher)
				}
			}
		})
		return flusher
	}

	// Fast path: every item in the batch belongs to one store.
	firstStore := items[0].store
	singleStore := true
	for _, item := range items[1:] {
		if item.store != firstStore {
			singleStore = false
			break
		}
	}
	if singleStore {
		getFlusher(firstStore).enqueue(items)
		return
	}

	grouped := make(map[*database.Store][]batchItem[T], 4)
	for _, item := range items {
		grouped[item.store] = append(grouped[item.store], item)
	}
	for store, group := range grouped {
		getFlusher(store).enqueue(group)
	}
}

func (b *storeBatcher[T]) flushPending(flusher *storeFlusher[T]) bool {
	// Wait before taking the batch so hits for a queued tenant can still
	// coalesce instead of opening many small transactions at once.
	if b.writers != nil {
		b.writers <- struct{}{}
		defer func() { <-b.writers }()
	}
	group, more := flusher.take(b.maxCoalesceSize)
	if len(group) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.persistTimeout)
	var routes map[uuid.UUID]error
	values := make([]T, 0, len(group))
	write := func() error {
		for _, item := range group {
			if routes[item.siteID] == nil {
				values = append(values, item.value)
			}
		}
		if len(values) == 0 {
			return nil
		}
		return b.persist(flusher.store, ctx, values)
	}
	var err error
	if b.tenantMgr != nil {
		routes = make(map[uuid.UUID]error)
		for _, item := range group {
			routes[item.siteID] = nil
		}
		err = b.tenantMgr.WithIngestRoutes(ctx, flusher.store, routes, write)
	} else {
		err = write()
	}
	cancel()

	if err != nil {
		b.logger.Error("Failed to flush batched ingest records", "kind", b.kind, "count", len(values), "error", err)
	} else if b.logger.Enabled(context.Background(), slog.LevelDebug) {
		b.logger.Debug("Flushed batched ingest records", "kind", b.kind, "count", len(values))
	}

	for _, item := range group {
		if routeErr := routes[item.siteID]; routeErr != nil {
			item.complete(routeErr)
			continue
		}
		item.complete(err)
	}
	return more
}
