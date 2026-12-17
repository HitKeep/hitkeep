package ttlcache

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestFixedExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New[string, int](5, time.Minute)
		c.Add("start", 1)
		time.Sleep(10 * time.Second)
		c.Add("get", 2)
		c.Add("peek", 3)
		c.Add("list", 4)
		time.Sleep(40 * time.Second)
		c.Add("start", 5)
		if v, ok := c.Get("get"); !ok || v != 2 {
			t.Fatal("entry expired early")
		}
		// Between sweeps, reads still enforce the exact deadline.
		time.Sleep(20 * time.Second)
		if v, ok := c.Get("get"); ok || v != 0 {
			t.Fatal("reading extended the deadline")
		}
		if v, ok := c.Peek("peek"); ok || v != 0 {
			t.Fatal("peek returned expired data")
		}
		if !slices.Equal(c.Values(), []int{5}) || !slices.Equal(c.Keys(), []string{"start"}) {
			t.Fatal("expected only the refreshed entry")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if c.armed || c.items.Len() != 0 {
			t.Fatal("idle cache did not drain and stop")
		}
	})
}

func TestLRUAndNegativeHits(t *testing.T) {
	c := New[int, *int](2, time.Minute)
	c.Add(1, nil)
	c.Add(2, new(int))
	if v, ok := c.Get(1); !ok || v != nil {
		t.Fatal("lost negative hit")
	}
	c.Peek(2)
	c.Add(3, nil)
	if !slices.Equal(c.Keys(), []int{1, 3}) {
		t.Fatal("expected Get to refresh recency and Peek to preserve it")
	}
	c.Remove(1)
	if c.Len() != 1 {
		t.Fatal("remove failed")
	}
	c.Purge()
	if c.Len() != 0 {
		t.Fatal("purge failed")
	}
}
