package ingest

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsqio/go-nsq"

	"hitkeep/database"
)

const (
	ingestBatchSize           = 512
	ingestMaxCoalesceSize     = 2048
	ingestBatchFlushInterval  = 100 * time.Millisecond
	ingestPersistTimeout      = 10 * time.Second
	ingestConsumerConcurrency = 512
)

var errBatcherStopped = errors.New("ingest batcher stopped")

type batchItem[T any] struct {
	message  *nsq.Message
	value    T
	store    *database.Store
	siteID   uuid.UUID
	logAttrs []any
	result   chan error
}

type storeBatcher[T any] struct {
	kind            string
	logger          *slog.Logger
	batchSize       int
	maxCoalesceSize int
	flushInterval   time.Duration
	persistTimeout  time.Duration
	persist         func(*database.Store, context.Context, []T) error

	items chan batchItem[T]
	done  chan struct{}
	once  sync.Once
}

// storeFlusher serializes persistence for one DuckDB store while allowing
// different tenant stores to flush in parallel and coalescing items that arrive
// while a flush is already running.
type storeFlusher[T any] struct {
	store  *database.Store
	mu     sync.Mutex
	closed bool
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

func (f *storeFlusher[T]) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	select {
	case f.notify <- struct{}{}:
	default:
	}
}

func (f *storeFlusher[T]) take(limit int) ([]batchItem[T], bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) == 0 {
		return nil, f.closed
	}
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
	return batch, false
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
		items:           make(chan batchItem[T], max(batchSize*2, 128)),
		done:            make(chan struct{}),
	}
	go b.run()
	return b
}

func (b *storeBatcher[T]) Enqueue(item batchItem[T]) (<-chan error, error) {
	select {
	case <-b.done:
		return nil, errBatcherStopped
	default:
	}

	item.result = make(chan error, 1)
	b.items <- item
	return item.result, nil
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
					flusher.close()
				}
				flusherWG.Wait()
				return
			}
			pending = append(pending, item)
			if len(pending) >= b.batchSize {
				b.dispatch(pending, flushers, &flusherWG)
				pending = make([]batchItem[T], 0, b.batchSize)
			}
		case <-ticker.C:
			if len(pending) == 0 {
				continue
			}
			b.dispatch(pending, flushers, &flusherWG)
			pending = make([]batchItem[T], 0, b.batchSize)
		}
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
			for {
				batch, done := flusher.take(b.maxCoalesceSize)
				if len(batch) > 0 {
					b.flushStore(flusher.store, batch)
					continue
				}
				if done {
					return
				}
				<-flusher.notify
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

func (b *storeBatcher[T]) flushStore(store *database.Store, group []batchItem[T]) {
	values := make([]T, len(group))
	for i := range group {
		values[i] = group[i].value
	}

	ctx, cancel := context.WithTimeout(context.Background(), b.persistTimeout)
	err := b.persist(store, ctx, values)
	cancel()

	if err != nil {
		b.logger.Error("Failed to flush batched ingest records", "kind", b.kind, "count", len(group), "error", err)
	} else if b.logger.Enabled(context.Background(), slog.LevelDebug) {
		b.logger.Debug("Flushed batched ingest records", "kind", b.kind, "count", len(group))
	}

	for _, item := range group {
		item.result <- err
		close(item.result)
	}
}
