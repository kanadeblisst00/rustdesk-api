package cache

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type reentrantValue struct {
	cache *MemoryCache
	value string
}

func TestFileCacheExpiryAndWriteErrors(t *testing.T) {
	c := testFileCache(t)
	if err := c.Set("key", "old", 60); err != nil {
		t.Fatal(err)
	}
	// Failed serialization must leave the existing value readable.
	if err := c.Set("key", make(chan int), 60); err == nil {
		t.Fatal("unsupported JSON value was accepted")
	}
	var value string
	if err := c.Get("key", &value); err != nil || value != "old" {
		t.Fatalf("failed write changed old value: %q, %v", value, err)
	}
	past := time.Now().Add(-time.Minute)
	if err := os.Chtimes(c.fileName("key"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := c.Get("key", &value); !os.IsNotExist(err) {
		t.Fatalf("expired entry returned %v", err)
	}
	if _, err := os.Stat(c.fileName("key")); !os.IsNotExist(err) {
		t.Fatalf("expired entry was not removed: %v", err)
	}
	// A directory at the destination forces replacement to fail after the
	// temporary file has been written; the failure must not leak temp files.
	if err := os.Mkdir(c.fileName("blocked"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("blocked", "value", 60); err == nil {
		t.Fatal("replacement error was swallowed")
	}
	entries, err := os.ReadDir(c.Dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("temporary files leaked after failed write: %v, %v", entries, err)
	}
}

// MemoryCache clears the destination before decoding, so callback dependencies
// live outside the decoded value, just as an application-level cache would.
var decodingCaches sync.Map

func (v reentrantValue) MarshalJSON() ([]byte, error) {
	var seed string
	if err := v.cache.Get("seed", &seed); err != nil {
		return nil, err
	}
	return json.Marshal(seed)
}

func (v *reentrantValue) UnmarshalJSON(data []byte) error {
	cache, ok := decodingCaches.Load(string(data))
	if !ok {
		return fmt.Errorf("missing decoder test cache")
	}
	var seed string
	if err := cache.(*MemoryCache).Get("seed", &seed); err != nil {
		return err
	}
	return json.Unmarshal(data, &v.value)
}

func TestMemoryCodecDoesNotHoldCacheLock(t *testing.T) {
	for _, operation := range []string{"encode", "decode"} {
		t.Run(operation, func(t *testing.T) {
			c := NewMemoryCache(0)
			t.Cleanup(c.stopEviction)
			if err := c.Set("seed", "value", 60); err != nil {
				t.Fatal(err)
			}
			decodingCaches.Store(`"value"`, c)
			t.Cleanup(func() { decodingCaches.Delete(`"value"`) })
			done := make(chan error, 1)
			go func() {
				if operation == "encode" {
					done <- c.Set("encoded", reentrantValue{cache: c}, 60)
				} else {
					v := &reentrantValue{cache: c}
					err := c.Get("seed", v)
					if err == nil && v.value != "value" {
						err = fmt.Errorf("decoded value = %q", v.value)
					}
					done <- err
				}
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("JSON callback deadlocked while reading the same cache")
			}
		})
	}
}

func TestMemoryGetRejectsNilPointer(t *testing.T) {
	c := NewMemoryCache(0)
	t.Cleanup(c.stopEviction)
	var target *string
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("typed nil destination panicked: %v", p)
		}
	}()
	if err := c.Get("missing", target); err == nil {
		t.Fatal("nil destination was accepted")
	}
}

func TestFileCacheReadWaitsForWriter(t *testing.T) {
	c := testFileCache(t)
	if err := c.Set("key", "complete", 60); err != nil {
		t.Fatal(err)
	}
	lock := c.getLock(c.fileName("key"))
	lock.Lock()
	done := make(chan error, 1)
	go func() {
		var value string
		done <- c.Get("key", &value)
	}()
	select {
	case err := <-done:
		lock.Unlock()
		t.Fatalf("reader entered an active write, error=%v", err)
	case <-time.After(100 * time.Millisecond):
		lock.Unlock()
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader did not resume after the writer")
	}
}

func TestFileCacheConcurrentInstances(t *testing.T) {
	dir := t.TempDir()
	const workers = 4
	clients := make([]*FileCache, workers)
	value := strings.Repeat("cached", 8192)
	for i := range clients {
		clients[i] = NewFileCache()
		clients[i].SetDir(dir)
	}
	if err := clients[0].Set("shared", value, 60); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	failures := make(chan error, workers)
	for _, c := range clients {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := 0; i < 25; i++ {
				if err := c.Set("shared", value, 60); err != nil {
					failures <- err
					return
				}
				var got string
				if err := c.Get("shared", &got); err != nil {
					failures <- err
					return
				}
				if got != value {
					failures <- fmt.Errorf("incomplete cache value: %d bytes", len(got))
					return
				}
			}
		}()
	}
	wait.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}
