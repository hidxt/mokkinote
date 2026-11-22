package notes

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func setupNotesEnv(t *testing.T) (*Service, *auth.Service, *db.Store, string, *auth.FakeClock) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "data", "mokkinote.db")
	manifestPath := filepath.Join(tmp, "keys", "key-manifest.json")
	kek, _ := mrypto.GenerateRandomKey32()
	m, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: filepath.Join(tmp, "data"), DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 16, 30, 0, 0, time.UTC)) // 2026-11-23 00:30 in Asia/Shanghai!
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	tok, _ := authSvc.EnsureBootstrapRow(ctx, "")
	initRes, err := authSvc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken:       tok,
		Username:         "admin01",
		Password:         "StrongPass#2026!",
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "test", true)
	if err != nil {
		t.Fatal(err)
	}
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	svc := NewService(store, authSvc, syncSvc, fc)
	t.Cleanup(func() {
		_ = store.Close()
		keys.Zero()
	})
	return svc, authSvc, store, initRes.User.ID, fc
}

func TestNotesCRUDCommentsLinksTagsFTS5SharesAndTimezoneStats(t *testing.T) {
	ctx := context.Background()
	svc, _, _, ownerID, fc := setupNotesEnv(t)

	// 1. Tag style with blur_content=true for #secret
	if _, err := svc.UpsertTagStyle(ctx, ownerID, UpsertTagStyleRequest{
		Pattern:         "secret",
		BackgroundColor: "#4A3A3A",
		BlurContent:     true,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Create note 1 & note 2 with #secret/vault and task list + code.
	n1, err := svc.CreateNote(ctx, ownerID, CreateNoteRequest{
		ContentMd: "# Architecture Plan\n\n- [ ] Build M2\n```go\nfmt.Println(\"#notatag\")\n```\n#work/m2 #secret/vault",
		IsPinned:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !n1.BlurContent || !n1.Properties.HasIncompleteTasks || !n1.Properties.HasCode {
		t.Fatalf("unexpected parsed note properties/blur: %+v", n1)
	}
	for _, tag := range n1.Tags {
		if tag == "notatag" {
			t.Fatal("code block literal #notatag should not be parsed as tag")
		}
	}

	n2, err := svc.CreateNote(ctx, ownerID, CreateNoteRequest{
		ContentMd:     "# Followup\nRefers to note 1 #work/m2",
		LinkedNoteIDs: []string{n1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Comments MUST NOT appear in top-level ListNotes feed!
	if _, err := svc.CreateComment(ctx, ownerID, n1.ID, "Internal comment only", nil); err != nil {
		t.Fatal(err)
	}
	feed, _, err := svc.ListNotes(ctx, ownerID, ListNotesFilter{Status: "active"})
	if err != nil || len(feed) != 2 {
		t.Fatalf("expected strictly 2 top-level notes (excluding comments), got %d err=%v", len(feed), err)
	}

	// 4. Bidirectional backlink visible on n1 detail.
	detail, err := svc.GetNoteDetail(ctx, ownerID, n1.ID)
	if err != nil || len(detail.Backlinks) != 1 || detail.Backlinks[0].SourceNoteID != n2.ID {
		t.Fatalf("expected 1 backlink from n2, got %+v err=%v", detail.Backlinks, err)
	}

	// 5. Optimistic locking conflict (409 RevisionConflictError with serverSnapshot).
	updatedMd := "# Architecture Plan v2\nUpdated #work/m2"
	n1v2, err := svc.UpdateNote(ctx, ownerID, n1.ID, UpdateNoteRequest{ExpectedRevision: 1, ContentMd: &updatedMd})
	if err != nil || n1v2.Revision != 2 {
		t.Fatalf("UpdateNote rev 1->2 failed: %+v err=%v", n1v2, err)
	}
	staleMd := "stale edit"
	_, err = svc.UpdateNote(ctx, ownerID, n1.ID, UpdateNoteRequest{ExpectedRevision: 1, ContentMd: &staleMd})
	var revErr *auth.RevisionConflictError
	if !errors.As(err, &revErr) || revErr.ServerRev != 2 || revErr.ServerSnapshot == nil {
		t.Fatalf("expected RevisionConflictError with serverRev=2, got %v", err)
	}

	// 6. FTS5 search + SQL injection payload safety (SEC-01).
	hits, err := svc.SearchAll(ctx, ownerID, "Architecture", "note", 20)
	if err != nil || len(hits) != 1 || hits[0].EntityID != n1.ID {
		t.Fatalf("expected FTS5 hit on n1, got %+v err=%v", hits, err)
	}
	if _, err := svc.SearchAll(ctx, ownerID, `' OR 1=1; DROP TABLE notes; --`, "note", 20); err != nil {
		t.Fatalf("SQLi payload should not error FTS5 search: %v", err)
	}

	// 7. Public share isolation + expiry check (SEC-04).
	exp := fc.Now().Add(1 * time.Hour)
	sh, err := svc.CreateNoteShare(ctx, ownerID, n1.ID, true, &exp)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := svc.GetPublicShare(ctx, sh.ShareToken)
	if err != nil || pub.NoteID != n1.ID {
		t.Fatalf("GetPublicShare active failed: %+v err=%v", pub, err)
	}
	fc.Advance(2 * time.Hour)
	if _, err := svc.GetPublicShare(ctx, sh.ShareToken); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("expected expired share rejected with ErrNotFound, got %v", err)
	}

	// 8. Calendar stats grouped in Asia/Shanghai (2026-11-22 16:30 UTC -> 2026-11-23 in Asia/Shanghai!).
	stats, err := svc.GetCalendarStats(ctx, ownerID, 2026, 11, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Timezone != "Asia/Shanghai" || len(stats.Days) != 1 || stats.Days[0].Date != "2026-11-23" || stats.Days[0].Count != 2 {
		t.Fatalf("expected 2026-11-23 (Asia/Shanghai) count=2, got %+v", stats)
	}
}
