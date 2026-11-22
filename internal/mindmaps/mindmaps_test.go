package mindmaps

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func TestMindmapValidationLimitsAndCycleDetection(t *testing.T) {
	// 1. Cycle / duplicate nodeId MUST be rejected.
	dupTree := &NodeV1{
		NodeID: "root",
		Text:   "Root",
		Children: []*NodeV1{
			{NodeID: "dup", Text: "A"},
			{NodeID: "dup", Text: "B"},
		},
	}
	if _, err := ValidateTree(dupTree); !errors.Is(err, ErrInvalidTree) {
		t.Fatalf("expected ErrInvalidTree on duplicate nodeId, got %v", err)
	}

	// 2. Depth > 32 MUST be rejected (TC-SEC-06-MINDMAP-DEPTH).
	root := &NodeV1{NodeID: "n1", Text: "L1"}
	cur := root
	for i := 2; i <= MaxTreeDepth+1; i++ {
		child := &NodeV1{NodeID: fmt.Sprintf("n%d", i), Text: "deep"}
		cur.Children = []*NodeV1{child}
		cur = child
	}
	if _, err := ValidateTree(root); !errors.Is(err, ErrInvalidTree) {
		t.Fatalf("expected ErrInvalidTree for depth=%d, got %v", MaxTreeDepth+1, err)
	}

	// 3. Nodes > 2000 MUST be rejected.
	wideRoot := &NodeV1{NodeID: "root", Text: "Wide"}
	for i := range MaxTreeNodes {
		wideRoot.Children = append(wideRoot.Children, &NodeV1{NodeID: fmt.Sprintf("c-%d", i), Text: "x"})
	}
	if _, err := ValidateTree(wideRoot); !errors.Is(err, ErrInvalidTree) {
		t.Fatalf("expected ErrInvalidTree for >2000 nodes, got %v", err)
	}

	// 4. Malicious CSS injection in style.fill MUST be rejected.
	badStyle := &NodeV1{
		NodeID: "root",
		Text:   "Root",
		Style:  &NodeStyle{Fill: "red; background: url(javascript:alert(1))"},
	}
	if _, err := ValidateTree(badStyle); !errors.Is(err, ErrInvalidTree) {
		t.Fatalf("expected ErrInvalidTree on unsafe CSS fill, got %v", err)
	}
}

func TestMindmapCRUDRevisionConflictAndGracefulNoteDegradation(t *testing.T) {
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
	defer func() { _ = store.Close(); keys.Zero() }()

	cfg := &config.Config{DataDir: filepath.Join(tmp, "data"), DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	tok, _ := authSvc.EnsureBootstrapRow(ctx, "")
	initRes, err := authSvc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: tok, Username: "admin01", Password: "StrongPass#2026!", InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "test", true)
	if err != nil {
		t.Fatal(err)
	}
	ownerID := initRes.User.ID
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	notesSvc := notes.NewService(store, authSvc, syncSvc, fc)
	mmSvc := NewService(store, syncSvc, fc)

	note1, err := notesSvc.CreateNote(ctx, ownerID, notes.CreateNoteRequest{ContentMd: "# Target Note"})
	if err != nil {
		t.Fatal(err)
	}

	doc, err := mmSvc.Create(ctx, ownerID, CreateRequest{
		Title:  "Project Map",
		Layout: "mindmap_balanced",
		Tree: &NodeV1{
			NodeID: "root",
			Text:   "MokkiNote",
			Children: []*NodeV1{
				{NodeID: "n1", Text: "Backend", LinkedNoteIDs: []string{note1.ID}, Style: &NodeStyle{Shape: "rounded", Fill: "#E6EFEA"}},
			},
		},
	})
	if err != nil || doc.NodeCount != 2 || doc.LinkedNoteCount != 1 {
		t.Fatalf("Create mindmap unexpected: %+v err=%v", doc, err)
	}

	// Optimistic locking conflict check.
	newTitle := "Project Map v2"
	if _, err := mmSvc.Update(ctx, ownerID, doc.ID, UpdateRequest{ExpectedRevision: 1, Title: &newTitle}); err != nil {
		t.Fatal(err)
	}
	staleTitle := "Stale"
	_, err = mmSvc.Update(ctx, ownerID, doc.ID, UpdateRequest{ExpectedRevision: 1, Title: &staleTitle})
	var revErr *auth.RevisionConflictError
	if !errors.As(err, &revErr) || revErr.ServerRev != 2 {
		t.Fatalf("expected 409 RevisionConflictError, got %v", err)
	}

	// Soft-delete linked note -> GetLinks degrades gracefully to status="deleted".
	if err := notesSvc.DeleteNote(ctx, ownerID, note1.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	links, err := mmSvc.GetLinks(ctx, ownerID, doc.ID)
	if err != nil || len(links) != 1 || links[0].Status != "deleted" {
		t.Fatalf("expected graceful status=deleted link, got %+v err=%v", links, err)
	}

	// Export Markdown outline.
	_, md, err := mmSvc.Export(ctx, ownerID, doc.ID, "markdown")
	if err != nil || md == "" {
		t.Fatalf("Export markdown failed: %v", err)
	}
}
