package persistence

import (
	"context"
	"testing"
	"time"
)

func TestPurgeInactiveBeforeRetainsOnlyRecentSessions(t *testing.T) {
	db, err := Open(context.Background(), t.TempDir()+"/sessions.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := NewSessionRepository(db)
	payloads := NewPayloadStore(db)
	messages := NewMessageRepository(db)
	events := NewFrontendEventRepository(db)
	now := time.Now().UTC()
	for _, value := range []Session{{ID: "old-slack", Source: "slack", CreatedAt: now.Add(-91 * 24 * time.Hour), UpdatedAt: now.Add(-91 * 24 * time.Hour)}, {ID: "old-web", Source: "web", CreatedAt: now.Add(-91 * 24 * time.Hour), UpdatedAt: now.Add(-91 * 24 * time.Hour)}, {ID: "new-slack", Source: "slack", CreatedAt: now, UpdatedAt: now}} {
		if _, err := repo.Create(context.Background(), value); err != nil {
			t.Fatal(err)
		}
	}
	oldMessagePayload, err := payloads.Put(context.Background(), []byte("old message"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messages.Append(context.Background(), Message{SessionID: "old-slack", Role: MessageRoleUser, PayloadRef: oldMessagePayload.ID}); err != nil {
		t.Fatal(err)
	}
	oldEventPayload, err := payloads.Put(context.Background(), []byte("old event"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := events.Insert(context.Background(), FrontendEvent{SessionID: "old-slack", Kind: "message", PayloadRef: oldEventPayload.ID}); err != nil {
		t.Fatal(err)
	}
	activePayload, err := payloads.Put(context.Background(), []byte("active"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messages.Append(context.Background(), Message{SessionID: "new-slack", Role: MessageRoleUser, PayloadRef: activePayload.ID}); err != nil {
		t.Fatal(err)
	}
	deleted, err := repo.PurgeInactiveBefore(context.Background(), now.Add(-90*24*time.Hour))
	if err != nil || deleted != 2 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	if _, err := repo.Get(context.Background(), "old-slack"); err != ErrSessionNotFound {
		t.Fatalf("old slack err=%v", err)
	}
	if _, err := repo.Get(context.Background(), "old-web"); err != ErrSessionNotFound {
		t.Fatalf("old web err=%v", err)
	}
	if _, err := repo.Get(context.Background(), "new-slack"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := payloads.Get(context.Background(), oldMessagePayload.ID); err != ErrPayloadNotFound {
		t.Fatalf("old message payload err=%v", err)
	}
	if _, _, err := payloads.Get(context.Background(), oldEventPayload.ID); err != ErrPayloadNotFound {
		t.Fatalf("old event payload err=%v", err)
	}
	if _, _, err := payloads.Get(context.Background(), activePayload.ID); err != nil {
		t.Fatal(err)
	}
}
