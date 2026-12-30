package web

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheBoundsAndOwnership(t *testing.T) {
	c := newResultCache(16<<10, 3, 2)
	type value struct {
		Data  []byte
		Names []string
	}
	loads := 0
	get := func(key string) value {
		v, err := memoized(context.Background(), c, key, func() (value, error) { loads++; return value{[]byte("original"), []string{"name"}}, nil })
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := get("a")
	v.Data[0] = 'X'
	v.Names[0] = "changed"
	v = get("a")
	if string(v.Data) != "original" || v.Names[0] != "name" || loads != 1 {
		t.Fatal("cache entry was mutated")
	}
	get("b")
	get("c")
	get("a")
	get("d") // b is least recently used.
	before := loads
	get("b")
	if loads != before+1 {
		t.Fatal("LRU did not evict b")
	}
	stats := c.snapshot()
	if stats.Bytes > c.maxBytes || stats.Entries > 3 || stats.Evictions == 0 {
		t.Fatalf("cache bounds: %+v", stats)
	}
	for i := 0; i < 2; i++ {
		_, err := memoized(context.Background(), c, "oversize", func() ([]byte, error) { return make([]byte, 8192), nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	if c.snapshot().Rejected == 0 {
		t.Fatal("oversized entry was not rejected")
	}
	want := errors.New("native failure")
	attempts := 0
	for i := 0; i < 2; i++ {
		_, err := c.load(context.Background(), "failure", func() ([]byte, error) { attempts++; return nil, want })
		if !errors.Is(err, want) {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatal("negative result was cached")
	}
	byteBound := newResultCache(4096, 100, 2)
	for i := 0; i < 20; i++ {
		_, err := byteBound.load(context.Background(), string(rune('a'+i)), func() ([]byte, error) { return make([]byte, 600), nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	if stats := byteBound.snapshot(); stats.Bytes > 4096 || stats.Evictions == 0 || stats.Entries >= 20 {
		t.Fatalf("byte eviction failed: %+v", stats)
	}
}

func TestCacheConcurrentLoadsAndCancellation(t *testing.T) {
	c := newResultCache(64<<10, 10, 2)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	loader := func() ([]byte, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return []byte("one result"), nil
	}
	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	failures := make(chan error, 16)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := c.load(context.Background(), "same", loader)
		if err != nil {
			failures <- err
		}
	}()
	<-started
	waiterDone := make(chan error, 1)
	go func() { _, err := c.load(waiterCtx, "same", loader); waiterDone <- err }()
	cancelWaiter()
	if err := <-waiterDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting cancellation: %v", err)
	}
	for i := 0; i < 7; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := c.load(context.Background(), "same", loader)
			if err != nil {
				failures <- err
			} else if string(data) != "one result" {
				failures <- errors.New("wrong shared result")
			}
		}()
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.load(cancelled, "same", loader); !errors.Is(err, context.Canceled) {
		t.Fatal("waiter ignored cancellation")
	}
	// Give readers time to join; correctness does not depend on all joining.
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if calls.Load() != 1 || c.snapshot().Flights != 0 {
		t.Fatalf("duplicate/leaked work: %d %+v", calls.Load(), c.snapshot())
	}
	// Cancellation of the owner does not poison a still-live follower.
	owner, cancelOwner := context.WithCancel(context.Background())
	ownerStarted := make(chan struct{})
	ownerDone := make(chan error, 1)
	go func() {
		_, err := c.load(owner, "retry", func() ([]byte, error) { close(ownerStarted); <-owner.Done(); return nil, owner.Err() })
		ownerDone <- err
	}()
	<-ownerStarted
	follower := make(chan error, 1)
	go func() {
		data, err := c.load(context.Background(), "retry", func() ([]byte, error) { return []byte("retry succeeded"), nil })
		if err == nil && string(data) != "retry succeeded" {
			err = errors.New("wrong retry data")
		}
		follower <- err
	}()
	cancelOwner()
	if err := <-ownerDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-follower; err != nil {
		t.Fatal(err)
	}
}

func TestCachePanicCleanup(t *testing.T) {
	c := newResultCache(4096, 2, 1)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("loader panic disappeared")
			}
		}()
		c.load(context.Background(), "panic", func() ([]byte, error) { panic("test") })
	}()
	if c.snapshot().Flights != 0 {
		t.Fatal("panic leaked inflight work")
	}
	data, err := c.load(context.Background(), "panic", func() ([]byte, error) { return []byte("recovered"), nil })
	if err != nil || string(data) != "recovered" {
		t.Fatal("cache remained blocked after panic")
	}
}
