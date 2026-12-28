package session

import (
	"context"
	"mcp-core/internal/domain"
	"testing"
	"time"
)

func TestMemorySessionStore(t *testing.T) {
	store := NewMemorySessionStore()
	ctx := context.Background()

	sess := &domain.Session{
		ID:        "sess_test_123",
		TenantID:  "tenant_abc",
		ApiKey:    "sk_live_12345",
		CreatedAt: time.Now(),
	}

	// 1. Create Session
	err := store.CreateSession(ctx, sess, 10*time.Minute)
	if err != nil {
		t.Fatalf("expected nil error on CreateSession, got: %v", err)
	}

	// 2. Get Session
	got, err := store.GetSession(ctx, "sess_test_123")
	if err != nil || got == nil {
		t.Fatalf("expected session to exist, got: %v, err: %v", got, err)
	}
	if got.TenantID != "tenant_abc" {
		t.Fatalf("expected tenant_abc, got %s", got.TenantID)
	}

	// 3. Touch Session
	oldLastSeen := got.LastSeen
	time.Sleep(5 * time.Millisecond)
	err = store.TouchSession(ctx, "sess_test_123", 10*time.Minute)
	if err != nil {
		t.Fatalf("expected nil error on TouchSession, got: %v", err)
	}
	updated, _ := store.GetSession(ctx, "sess_test_123")
	if !updated.LastSeen.After(oldLastSeen) {
		t.Fatalf("expected LastSeen to be updated after TouchSession")
	}

	// 4. Delete Session
	err = store.DeleteSession(ctx, "sess_test_123")
	if err != nil {
		t.Fatalf("expected nil error on DeleteSession, got: %v", err)
	}
	deleted, _ := store.GetSession(ctx, "sess_test_123")
	if deleted != nil {
		t.Fatalf("expected session to be deleted, got: %v", deleted)
	}
}

func TestRedisSessionStore_Fallback(t *testing.T) {
	// With nil client, RedisSessionStore seamlessly delegates to in-memory store
	store := NewRedisSessionStore(nil)
	ctx := context.Background()

	sess := &domain.Session{
		ID:        "sess_fallback_999",
		TenantID:  "tenant_fallback",
		ApiKey:    "sk_live_fallback",
		CreatedAt: time.Now(),
	}

	err := store.CreateSession(ctx, sess, 5*time.Minute)
	if err != nil {
		t.Fatalf("expected nil error on fallback CreateSession, got: %v", err)
	}

	got, err := store.GetSession(ctx, "sess_fallback_999")
	if err != nil || got == nil || got.TenantID != "tenant_fallback" {
		t.Fatalf("expected retrieved session via fallback, got: %v, err: %v", got, err)
	}

	err = store.DeleteSession(ctx, "sess_fallback_999")
	if err != nil {
		t.Fatalf("expected nil error on DeleteSession, got: %v", err)
	}
}
