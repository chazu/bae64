package store

import (
	"context"
	"testing"
)

func TestOutbox_EnqueueAndShip(t *testing.T) {
	s, err := Open(t.TempDir(), "test-app")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	ctx := context.Background()

	id1, err := s.EnqueueDirect(ctx, "event", []byte(`{"k":1}`))
	if err != nil {
		t.Fatalf("enqueue 1: %v", err)
	}
	id2, err := s.EnqueueDirect(ctx, "event", []byte(`{"k":2}`))
	if err != nil {
		t.Fatalf("enqueue 2: %v", err)
	}

	n, _ := s.CountUnshipped(ctx)
	if n != 2 {
		t.Fatalf("unshipped want 2 got %d", n)
	}

	batch, err := s.NextBatch(ctx, 10)
	if err != nil {
		t.Fatalf("next batch: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("batch len: %d", len(batch))
	}
	if batch[0].ID != id1 || batch[1].ID != id2 {
		t.Fatalf("batch order: %+v", batch)
	}
	if batch[0].ShippedAt != nil {
		t.Fatal("not yet shipped should have nil shipped_at")
	}

	if err := s.MarkShipped(ctx, []int64{id1, id2}); err != nil {
		t.Fatalf("mark shipped: %v", err)
	}

	n, _ = s.CountUnshipped(ctx)
	if n != 0 {
		t.Fatalf("unshipped after ship: %d", n)
	}

	again, _ := s.NextBatch(ctx, 10)
	if len(again) != 0 {
		t.Fatalf("expected empty batch after marking shipped, got %d", len(again))
	}
}

func TestOutbox_PersistsAcrossClose(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	s1, err := Open(dir, "test-app")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := s1.EnqueueDirect(ctx, "event", []byte(`{"k":"persist"}`)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	_ = s1.Close()

	s2, err := Open(dir, "test-app")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()

	n, _ := s2.CountUnshipped(ctx)
	if n != 1 {
		t.Fatalf("after restart want 1 unshipped, got %d", n)
	}
}
