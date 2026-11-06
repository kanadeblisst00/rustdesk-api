package cache

import (
	"testing"
	"time"
)

func TestMemoryOverwriteAccounting(t *testing.T) {
	m := NewMemoryCache(20)
	defer m.stopEviction()
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 50; i++ {
			if err := m.Set("a", "x", 60); err != nil {
				done <- err
				return
			}
		}
		done <- m.Set("b", "1234567", 60)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("overwrite/eviction did not terminate")
	}
	if m.usedBytes != 14 {
		t.Fatalf("size = %d, want 14", m.usedBytes)
	}
	if err := m.Set("b", "", 60); err != nil {
		t.Fatal(err)
	}
	if m.usedBytes != 7 {
		t.Fatalf("shrinking size = %d, want 7", m.usedBytes)
	}
	if err := m.Set("b", "1234567890123456", 60); err != nil {
		t.Fatal(err)
	}
	var old string
	if err := m.Get("a", &old); err != nil {
		t.Fatal(err)
	}
	if old != "" || m.usedBytes != 19 {
		t.Fatalf("wrong eviction: %q / %d", old, m.usedBytes)
	}
	m.mu.Lock()
	m.data["b"].Expiration = 0
	m.mu.Unlock()
	m.evictExpiredItems()
	if m.usedBytes != 0 || len(m.data) != 0 {
		t.Fatalf("expiry did not reset accounting: %d", m.usedBytes)
	}
}
