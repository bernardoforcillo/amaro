package cache

import (
	"testing"
	"time"
)

func TestMemoryCacheCloseStopsCleanupGoroutine(t *testing.T) {
	c := NewMemoryCache()
	c.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup goroutine still running after Close")
	}
}
