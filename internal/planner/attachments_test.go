package planner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTaskAttachmentsLifecycle(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	p, err := store.CreateProject(ctx, Project{Name: "demo", Path: "/tmp/demo"})
	if err != nil {
		t.Fatal(err)
	}
	att, err := store.SaveAttachment(ctx, "screen.png", "image/png", []byte("png-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTask(ctx, Task{ProjectID: p.ID, Title: "bug"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceTaskAttachments(ctx, task.ID, []string{att.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Name != "screen.png" {
		t.Fatalf("attachments: %+v", got.Attachments)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); err != nil {
		t.Fatalf("file: %v", err)
	}
	if err := store.DeleteTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.AttachmentPath(att.ID)); !os.IsNotExist(err) {
		t.Fatalf("attachment file still exists: %v", err)
	}
}
