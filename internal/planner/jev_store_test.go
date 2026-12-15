package planner

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestJevConfigStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	if _, err := store.GetJevConfig(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inicial = %v, quiero ErrNotFound", err)
	}
	checked := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	cfg := JevConfig{
		Provider: "openrouter", Model: "typesafe/jev-1.14", KeyEnc: "cifrado",
		Threshold: 0.90, Activated: true, Status: "ok", LatencyMS: 123,
		LastCheckAt: &checked,
	}
	if err := store.SaveJevConfig(ctx, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := store.GetJevConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "openrouter" || got.Model != "typesafe/jev-1.14" || got.KeyEnc != "cifrado" ||
		got.Threshold != 0.90 || !got.Activated || got.Status != "ok" || got.LatencyMS != 123 {
		t.Fatalf("got = %+v", got)
	}
	if got.LastCheckAt == nil || !got.LastCheckAt.Equal(checked) {
		t.Fatalf("last check = %v", got.LastCheckAt)
	}
	// Actualizar reemplaza la fila única sin duplicarla.
	cfg.Status = "invalid_key"
	cfg.Error = "rechazada"
	if err := store.SaveJevConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetJevConfig(ctx)
	if err != nil || got.Status != "invalid_key" || got.Error != "rechazada" {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if err := store.DeleteJevConfig(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetJevConfig(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("tras delete = %v", err)
	}
}
