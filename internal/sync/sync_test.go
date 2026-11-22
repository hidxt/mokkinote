package sync

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

func openTestStore(t *testing.T) *db.Store {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dek, _ := mrypto.GenerateRandomKey32()
	store, err := db.Open(ctx, filepath.Join(tmp, "sync.db"), dek)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestSyncChangesPaginationPruning410AndIdempotency(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	svc := NewService(store, NewHub(), fc)

	// Append 5 changes for userA and 2 for userB.
	var seqsA []int64
	err := store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		for i := range 5 {
			s, e := AppendChangeTx(ctx, conn, "userA", "note", "n-"+string(rune('1'+i)), "UPSERT", int64(i+1), fc.Now().UnixMilli())
			if e != nil {
				return e
			}
			seqsA = append(seqsA, s)
		}
		_, e := AppendChangeTx(ctx, conn, "userB", "note", "nb-1", "UPSERT", 1, fc.Now().UnixMilli())
		return e
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pull first 3 changes for userA -> strictly isolated from userB, hasMore=true.
	res1, err := svc.GetChanges(ctx, "userA", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res1.Changes) != 3 || !res1.HasMore {
		t.Fatalf("expected 3 changes hasMore=true, got len=%d hasMore=%v", len(res1.Changes), res1.HasMore)
	}

	// Prune logs before seqsA[3] -> cursor at seqsA[0] MUST return 410 ErrSyncCursorExpired (TC-SYNC-05).
	if err := svc.PruneBefore(ctx, "userA", seqsA[3]); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetChanges(ctx, "userA", seqsA[0], 50); !errors.Is(err, ErrSyncCursorExpired) {
		t.Fatalf("expected ErrSyncCursorExpired, got %v", err)
	}
	// Baseline resync (sinceSeq=0) still succeeds cleanly.
	resBase, err := svc.GetChanges(ctx, "userA", 0, 50)
	if err != nil || len(resBase.Changes) != 2 {
		t.Fatalf("expected 2 retained changes on baseline resync, got len=%d err=%v", len(resBase.Changes), err)
	}

	// Idempotency lookup: same hash replays, different hash conflicts.
	h1 := HashRequestBody([]byte(`{"contentMd":"hello"}`))
	h2 := HashRequestBody([]byte(`{"contentMd":"different"}`))
	if err := svc.SaveIdempotency(ctx, "userA", "idem-1", "POST /api/v1/notes", h1, 201, []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	rec, err := svc.LookupIdempotency(ctx, "userA", "idem-1", "POST /api/v1/notes", h1)
	if err != nil || rec == nil || rec.StatusCode != 201 {
		t.Fatalf("expected cached 201 record, got %+v err=%v", rec, err)
	}
	if _, err := svc.LookupIdempotency(ctx, "userA", "idem-1", "POST /api/v1/notes", h2); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestHubStrictUserTenantIsolation_SEC11(t *testing.T) {
	hub := NewHub()
	chA, cancelA := hub.Subscribe("userA")
	defer cancelA()
	chB, cancelB := hub.Subscribe("userB")
	defer cancelB()

	hub.Publish("userA", SyncHint{Seq: 42, EntityType: "note", EntityID: "n1", Op: "upsert", Revision: 1})

	select {
	case got := <-chA:
		if got.Seq != 42 || got.EntityID != "n1" {
			t.Fatalf("unexpected hint for userA: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("userA did not receive own hint")
	}

	select {
	case leaked := <-chB:
		t.Fatalf("SEC-11 VIOLATION: userB received userA's sync hint: %+v", leaked)
	case <-time.After(50 * time.Millisecond):
		// Expected: strict tenant isolation.
	}
}
