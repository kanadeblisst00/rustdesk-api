package cache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

func testFileCache(t testing.TB) *FileCache {
	t.Helper()
	c := NewFileCache()
	c.SetDir(t.TempDir())
	return c
}

// Redis integration cases run only when an isolated test instance is explicit.
func testRedis(t testing.TB) (*RedisCache, string) {
	t.Helper()
	addr := os.Getenv("RUSTDESK_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set RUSTDESK_TEST_REDIS_ADDR to run Redis integration tests")
	}
	c := NewRedis(&redis.Options{Addr: addr, Password: os.Getenv("RUSTDESK_TEST_REDIS_PASSWORD"), DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxRetries: -1})
	key := "rustdesk-api-test:" + uuid.NewString()
	t.Cleanup(func() {
		defer c.rdb.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := c.rdb.Del(ctx, key).Err(); err != nil {
			t.Errorf("clean test key: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("test Redis unavailable: %v", err)
	}
	return c, key
}
