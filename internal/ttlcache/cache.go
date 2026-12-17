// Package ttlcache provides bounded, concurrent caches with fixed lifetimes.
package ttlcache

import (
	"slices"
	"sync"
	"time"
	"weak"

	"github.com/hashicorp/golang-lru/v2/simplelru"
)

type entry[V any] struct {
	value   V
	expires time.Time
}

type Cache[K comparable, V any] struct {
	mu    sync.Mutex
	items *simplelru.LRU[K, entry[V]]
	ttl   time.Duration
	armed bool
}

func New[K comparable, V any](size int, ttl time.Duration) *Cache[K, V] {
	items, err := simplelru.NewLRU[K, entry[V]](size, nil)
	if err != nil {
		panic(err)
	}
	if ttl <= 0 {
		panic("ttlcache: nonpositive lifetime")
	}
	return &Cache[K, V]{items: items, ttl: ttl}
}

func (c *Cache[K, V]) Add(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items.Add(key, entry[V]{value, time.Now().Add(c.ttl)})
	if !c.armed {
		c.arm()
	}
}

// The timer only reclaims idle entries. It must not keep a closed tenant's
// cache alive. Reads enforce expiry independently, even if the timer runs late.
func (c *Cache[K, V]) arm() {
	c.armed = true
	ref := weak.Make(c)
	time.AfterFunc(c.ttl, func() {
		if cache := ref.Value(); cache != nil {
			cache.mu.Lock()
			defer cache.mu.Unlock()
			cache.armed = false
			if len(cache.liveKeys()) > 0 {
				cache.arm()
			}
		}
	})
}

func (c *Cache[K, V]) Get(key K) (V, bool) {
	return c.lookup(key, true)
}

func (c *Cache[K, V]) Peek(key K) (V, bool) {
	return c.lookup(key, false)
}

func (c *Cache[K, V]) lookup(key K, touch bool) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var item entry[V]
	var ok bool
	if touch {
		item, ok = c.items.Get(key)
	} else {
		item, ok = c.items.Peek(key)
	}
	if ok && time.Now().Before(item.expires) {
		return item.value, true
	}
	if ok {
		c.items.Remove(key)
	}
	var zero V
	return zero, false
}

func (c *Cache[K, V]) Remove(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items.Remove(key)
}

func (c *Cache[K, V]) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items.Purge()
}

// Caller holds mu. LRU order and expiration order can differ after a Get.
func (c *Cache[K, V]) liveKeys() []K {
	now := time.Now()
	return slices.DeleteFunc(c.items.Keys(), func(key K) bool {
		item, _ := c.items.Peek(key)
		if now.Before(item.expires) {
			return false
		}
		c.items.Remove(key)
		return true
	})
}

func (c *Cache[K, V]) Keys() []K {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.liveKeys()
}

func (c *Cache[K, V]) Values() []V {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := c.liveKeys()
	values := make([]V, len(keys))
	for i, key := range keys {
		item, _ := c.items.Peek(key)
		values[i] = item.value
	}
	return values
}

func (c *Cache[K, V]) Len() int {
	return len(c.Keys())
}
