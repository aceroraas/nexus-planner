package planner

import (
	"context"
	"path/filepath"
	"testing"
)

// (j) Conditional clear: a changed history deletes nothing.
func TestClearGlobalAssistantMessagesIfLast(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Empty history with a non-empty expectation: conflict, nothing deleted.
	if cleared, err := store.ClearGlobalAssistantMessagesIfLast(ctx, "m1"); err != nil || cleared {
		t.Fatalf("vacío con expectativa m1: cleared=%v err=%v", cleared, err)
	}
	first, _ := store.AddGlobalAssistantMessage(ctx, AssistantMessage{Role: "user", Content: "hola"})
	second, _ := store.AddGlobalAssistantMessage(ctx, AssistantMessage{Role: "assistant", Content: "ok"})

	// Stale baseline (external turn arrived after confirming): no deletion.
	if cleared, err := store.ClearGlobalAssistantMessagesIfLast(ctx, first.ID); err != nil || cleared {
		t.Fatalf("baseline viejo: cleared=%v err=%v", cleared, err)
	}
	// Empty expectation against a non-empty history: no deletion.
	if cleared, err := store.ClearGlobalAssistantMessagesIfLast(ctx, ""); err != nil || cleared {
		t.Fatalf("expectativa vacía: cleared=%v err=%v", cleared, err)
	}
	items, _ := store.ListGlobalAssistantMessages(ctx, 10)
	if len(items) != 2 {
		t.Fatalf("historial alterado tras conflictos: %+v", items)
	}
	// Exact baseline clears.
	if cleared, err := store.ClearGlobalAssistantMessagesIfLast(ctx, second.ID); err != nil || !cleared {
		t.Fatalf("baseline exacto: cleared=%v err=%v", cleared, err)
	}
	items, _ = store.ListGlobalAssistantMessages(ctx, 10)
	if len(items) != 0 {
		t.Fatalf("historial no limpio: %+v", items)
	}
	// Empty history with empty expectation clears (idempotent).
	if cleared, err := store.ClearGlobalAssistantMessagesIfLast(ctx, ""); err != nil || !cleared {
		t.Fatalf("vacío/vacío: cleared=%v err=%v", cleared, err)
	}
}

// (e) PreviousID round-trips through the intent store.
func TestGlobalAssistantRewindPreviousIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rw := GlobalAssistantRewind{
		TargetID: "t1", Action: "undo", SessionID: "ses_1",
		BoundaryID: "msg_u2", PreviousID: "msg_u1",
	}
	if err := store.SaveGlobalAssistantRewind(ctx, rw); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.GetGlobalAssistantRewind(ctx, "t1")
	if err != nil || !ok || got.PreviousID != "msg_u1" || got.BoundaryID != "msg_u2" {
		t.Fatalf("intent = %+v ok=%v err=%v", got, ok, err)
	}
}
