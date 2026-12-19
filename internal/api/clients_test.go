package api

import (
	"testing"
	"time"
)

func TestClientRegistryTTLAndDedupe(t *testing.T) {
	now := time.Unix(1000, 0)
	registry := newClientRegistry()
	registry.now = func() time.Time { return now }

	if got := registry.touch("client-a", "192.168.1.10", "ua"); got != 1 {
		t.Fatalf("touch a = %d, want 1", got)
	}
	if got := registry.touch("client-b", "192.168.1.11", "ua"); got != 2 {
		t.Fatalf("touch b = %d, want 2", got)
	}
	if got := registry.touch("client-a", "192.168.1.10", "ua"); got != 2 {
		t.Fatalf("repeat touch a = %d, want 2 (dedupe by id)", got)
	}
	now = now.Add(20 * time.Second)
	if got := registry.touch("client-b", "192.168.1.11", "ua"); got != 2 {
		t.Fatalf("refresh b = %d, want 2", got)
	}
	now = now.Add(15 * time.Second) // a is 35s old, b is 15s old
	if got := registry.count(); got != 1 {
		t.Fatalf("count after ttl = %d, want 1", got)
	}
	now = now.Add(40 * time.Second)
	if got := registry.count(); got != 0 {
		t.Fatalf("count after all expired = %d, want 0", got)
	}
}
