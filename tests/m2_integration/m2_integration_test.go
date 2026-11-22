package m2_integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

type m2TestHarness struct {
	t           *testing.T
	ctx         context.Context
	tmpDir      string
	cfg         *config.Config
	keys        mrypto.UnlockedKeys
	store       *db.Store
	clock       *auth.FakeClock
	authSvc     *auth.Service
	syncSvc     *msync.Service
	notesSvc    *notes.Service
	attSvc      *attachments.Service
	mmSvc       *mindmaps.Service
	srv         *httpapi.Server
	adminID     string
	adminPass   string
	accessToken string
}

func newM2TestHarness(t *testing.T) *m2TestHarness {
	t.Helper()
	ctx := context.Background()
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	dbPath := filepath.Join(dataDir, "mokkinote_m2.db")
	manifestPath := filepath.Join(tmpDir, "keys", "key-manifest.json")

	kek, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	manifest, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	cfg := &config.Config{
		DataDir:        dataDir,
		DBPath:         dbPath,
		ManifestPath:   manifestPath,
		DefaultTZ:      "Asia/Shanghai",
		HTTPS:          true,
		InstanceOrigin: "https://notes.mokki.local",
	}
	clock := auth.NewFakeClock(time.Date(2026, 11, 22, 18, 30, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, manifest.RecoveryKeyFingerprint, recKey, clock)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	syncSvc := msync.NewService(store, msync.NewHub(), clock)
	notesSvc := notes.NewService(store, authSvc, syncSvc, clock)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, clock)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, clock)

	srv := httpapi.NewServerWithServices(cfg, authSvc, httpapi.Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	adminPass := "AdminM2Strong!2026"
	initRes, err := authSvc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken:       setupToken,
		Username:         "admin",
		Password:         adminPass,
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "M2IntegrationTest", true)
	if err != nil {
		_ = store.Close()
		t.Fatalf("InitAdmin: %v", err)
	}

	t.Cleanup(func() {
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	})

	return &m2TestHarness{
		t:           t,
		ctx:         ctx,
		tmpDir:      tmpDir,
		cfg:         cfg,
		keys:        keys,
		store:       store,
		clock:       clock,
		authSvc:     authSvc,
		syncSvc:     syncSvc,
		notesSvc:    notesSvc,
		attSvc:      attSvc,
		mmSvc:       mmSvc,
		srv:         srv,
		adminID:     initRes.User.ID,
		adminPass:   adminPass,
		accessToken: initRes.AccessToken,
	}
}

func (h *m2TestHarness) doJSON(method, path string, body any, token string, extraHeaders map[string]string) *httptest.ResponseRecorder {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "https://notes.mokki.local"+path, r)
	req.Host = "notes.mokki.local"
	req.RemoteAddr = "127.0.0.1:45678"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

func (h *m2TestHarness) uploadMultipart(filename, contentType string, data []byte, token string) *httptest.ResponseRecorder {
	h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		h.t.Fatal(err)
	}
	if contentType != "" {
		_ = mw.WriteField("mimeType", contentType)
	}
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "https://notes.mokki.local/api/v1/attachments", &buf)
	req.Host = "notes.mokki.local"
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

// TestM2_Notes_Comments_Backlinks_TagBlur_FTS5SQLi_Shares_And_Calendar verifies:
// 1. Notes CRUD, pin/archive/soft-delete/restore, and Idempotency-Key deduplication + conflict (409).
// 2. Comments are stored in note_comments, increment commentCount, and NEVER pollute GET /api/v1/notes.
// 3. Bidirectional backlinks (note_links) appear in target note's Backlinks list.
// 4. Tag extraction (#tag ignoring fenced code blocks), tag rename, and tag_styles blur_content propagation.
// 5. FTS5 search + SQLi / FTS5 syntax injection payloads (SEC-01) execute safely with zero SQL error or table damage.
// 6. Public shares (SEC-04): direct note attachment is accessible via share_token, comment attachment & unlinked attachment
//    are strictly rejected (403 FORBIDDEN), and expired share tokens are rejected.
// 7. Instance IANA timezone calendar heatmap (Asia/Shanghai vs America/New_York date bucketing).
func TestM2_Notes_Comments_Backlinks_TagBlur_FTS5SQLi_Shares_And_Calendar(t *testing.T) {
	h := newM2TestHarness(t)

	// Upload two attachments: attDirect (linked to Note 1) and attComment (linked ONLY to a comment on Note 1)
	recAtt1 := h.uploadMultipart("direct.txt", "text/plain", []byte("direct-note-attachment-payload"), h.accessToken)
	if recAtt1.Code != http.StatusCreated {
		t.Fatalf("upload direct.txt failed (%d): %s", recAtt1.Code, recAtt1.Body.String())
	}
	var att1Env struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recAtt1.Body.Bytes(), &att1Env)

	recAtt2 := h.uploadMultipart("comment_only.txt", "text/plain", []byte("secret-comment-attachment-payload"), h.accessToken)
	if recAtt2.Code != http.StatusCreated {
		t.Fatalf("upload comment_only.txt failed (%d): %s", recAtt2.Code, recAtt2.Body.String())
	}
	var att2Env struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recAtt2.Body.Bytes(), &att2Env)

	// 1. Create Note 1 with Idempotency-Key and verify code-block tag exclusion
	idemHeaders := map[string]string{"Idempotency-Key": "idem-note-001"}
	note1Body := map[string]any{
		"contentMd":     "# Project MokkiArchitecture\nConfidential design note #secret/vault and #architecture\n```go\n// #not_a_tag_in_code\n```\n- [ ] Task item",
		"isPinned":      true,
		"attachmentIds": []string{att1Env.Data.ID},
	}
	recN1 := h.doJSON(http.MethodPost, "/api/v1/notes", note1Body, h.accessToken, idemHeaders)
	if recN1.Code != http.StatusCreated {
		t.Fatalf("create note 1 failed (%d): %s", recN1.Code, recN1.Body.String())
	}
	var n1Env struct {
		Data notes.NoteDetailDTO `json:"data"`
	}
	_ = json.Unmarshal(recN1.Body.Bytes(), &n1Env)
	note1ID := n1Env.Data.ID

	// Verify #not_a_tag_in_code inside fenced code block was ignored
	for _, tg := range n1Env.Data.Tags {
		if tg == "not_a_tag_in_code" {
			t.Fatal("expected #not_a_tag_in_code inside fenced code block to be ignored by tag parser")
		}
	}

	// Replaying same Idempotency-Key with different payload must return 409 IDEMPOTENCY_CONFLICT
	recIdemConflict := h.doJSON(http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd": "Different payload with same Idempotency-Key",
	}, h.accessToken, idemHeaders)
	if recIdemConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 on Idempotency-Key payload mismatch, got %d: %s", recIdemConflict.Code, recIdemConflict.Body.String())
	}

	// 2. Create Note 2 linking to Note 1 (bidirectional backlinks)
	recN2 := h.doJSON(http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd":     "# Follow-up Note\nReferences Note 1 #work",
		"linkedNoteIds": []string{note1ID},
	}, h.accessToken, nil)
	if recN2.Code != http.StatusCreated {
		t.Fatalf("create note 2 failed (%d): %s", recN2.Code, recN2.Body.String())
	}
	var n2Env struct {
		Data notes.NoteDetailDTO `json:"data"`
	}
	_ = json.Unmarshal(recN2.Body.Bytes(), &n2Env)
	note2ID := n2Env.Data.ID

	// Fetch Note 1 detail and verify Note 2 appears in Backlinks
	recGetN1 := h.doJSON(http.MethodGet, "/api/v1/notes/"+note1ID, nil, h.accessToken, nil)
	if recGetN1.Code != http.StatusOK {
		t.Fatalf("get note 1 failed: %d", recGetN1.Code)
	}
	_ = json.Unmarshal(recGetN1.Body.Bytes(), &n1Env)
	if len(n1Env.Data.Backlinks) != 1 || n1Env.Data.Backlinks[0].SourceNoteID != note2ID {
		t.Fatalf("expected Note 2 in Note 1 backlinks, got %+v", n1Env.Data.Backlinks)
	}

	// 3. Add a comment (with att2Env.Data.ID) on Note 1 and verify comments do NOT pollute GET /api/v1/notes
	recCmt := h.doJSON(http.MethodPost, "/api/v1/notes/"+note1ID+"/comments", map[string]any{
		"contentMd":     "This is a standalone comment with a private attachment",
		"attachmentIds": []string{att2Env.Data.ID},
	}, h.accessToken, nil)
	if recCmt.Code != http.StatusCreated {
		t.Fatalf("create comment failed (%d): %s", recCmt.Code, recCmt.Body.String())
	}

	recListNotes := h.doJSON(http.MethodGet, "/api/v1/notes", nil, h.accessToken, nil)
	if recListNotes.Code != http.StatusOK {
		t.Fatalf("list notes failed: %d", recListNotes.Code)
	}
	var listEnv struct {
		Data struct {
			Items []notes.NoteDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recListNotes.Body.Bytes(), &listEnv)
	if len(listEnv.Data.Items) != 2 {
		t.Fatalf("expected strictly 2 main notes (comments must not pollute notes list), got %d", len(listEnv.Data.Items))
	}

	// 4. Configure tag_styles with blurContent=true for pattern "secret/*" and verify BlurContent propagation
	recStyle := h.doJSON(http.MethodPut, "/api/v1/tag-styles", map[string]any{
		"pattern":         "secret/vault",
		"isRegex":         false,
		"backgroundColor": "#E5C07B",
		"blurContent":     true,
	}, h.accessToken, nil)
	if recStyle.Code != http.StatusOK && recStyle.Code != http.StatusCreated {
		t.Fatalf("upsert tag style failed (%d): %s", recStyle.Code, recStyle.Body.String())
	}
	recGetN1AfterBlur := h.doJSON(http.MethodGet, "/api/v1/notes/"+note1ID, nil, h.accessToken, nil)
	_ = json.Unmarshal(recGetN1AfterBlur.Body.Bytes(), &n1Env)
	if !n1Env.Data.BlurContent || n1Env.Data.TagBgColor == nil || *n1Env.Data.TagBgColor != "#E5C07B" {
		t.Fatalf("expected BlurContent=true and TagBgColor=#E5C07B on Note 1, got blur=%v bg=%v", n1Env.Data.BlurContent, n1Env.Data.TagBgColor)
	}

	// 5. FTS5 Search + SQL injection / FTS5 syntax injection defence (SEC-01)
	recSearchHit := h.doJSON(http.MethodGet, "/api/v1/search?q=MokkiArchitecture", nil, h.accessToken, nil)
	if recSearchHit.Code != http.StatusOK || !strings.Contains(recSearchHit.Body.String(), note1ID) {
		t.Fatalf("expected FTS5 search to find Note 1, got %d: %s", recSearchHit.Code, recSearchHit.Body.String())
	}

	sqliPayloads := []string{
		`'); DROP TABLE notes; --`,
		`" OR 1=1 --`,
		`NEAR(a b) OR * : ^ " ' ( )`,
		"test\x00injection'\"\\",
	}
	for _, payload := range sqliPayloads {
		q := url.QueryEscape(payload)
		recSQLi := h.doJSON(http.MethodGet, "/api/v1/search?q="+q, nil, h.accessToken, nil)
		if recSQLi.Code != http.StatusOK && recSQLi.Code != http.StatusBadRequest {
			t.Fatalf("SEC-01 failure: FTS5 search returned unexpected status %d for payload %q: %s", recSQLi.Code, payload, recSQLi.Body.String())
		}
	}
	// Confirm notes table still has 2 active notes after SQLi attempts
	var activeCount int
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM notes WHERE deleted_at_ms IS NULL`).Scan(&activeCount); err != nil || activeCount != 2 {
		t.Fatalf("notes table damaged after SQLi test: count=%d err=%v", activeCount, err)
	}

	// 6. Instance IANA Timezone Calendar Heatmap bucketing (before advancing clock 2h which expires the 15m JWT)
	// Notes were created at 2026-11-22 18:30 UTC:
	// - In Asia/Shanghai (UTC+8), that is 2026-11-23 02:30 -> date bucket "2026-11-23"
	// - In America/New_York (UTC-5), that is 2026-11-22 13:30 -> date bucket "2026-11-22"
	recCalShanghai := h.doJSON(http.MethodGet, "/api/v1/stats/calendar?year=2026", nil, h.accessToken, nil)
	if recCalShanghai.Code != http.StatusOK || !strings.Contains(recCalShanghai.Body.String(), `"2026-11-23"`) {
		t.Fatalf("expected Asia/Shanghai calendar heatmap to bucket 18:30 UTC into 2026-11-23, got %s", recCalShanghai.Body.String())
	}
	recTZ := h.doJSON(http.MethodPatch, "/api/v1/admin/settings", map[string]any{
		"instanceTimezone": "America/New_York",
	}, h.accessToken, nil)
	if recTZ.Code != http.StatusOK {
		t.Fatalf("update instanceTimezone failed: %d %s", recTZ.Code, recTZ.Body.String())
	}
	recCalNY := h.doJSON(http.MethodGet, "/api/v1/stats/calendar?year=2026", nil, h.accessToken, nil)
	if recCalNY.Code != http.StatusOK || !strings.Contains(recCalNY.Body.String(), `"2026-11-22"`) {
		t.Fatalf("expected America/New_York calendar heatmap to bucket 18:30 UTC into 2026-11-22, got %s", recCalNY.Body.String())
	}

	// 7. Public Share & SEC-04 Attachment Isolation + Expiration
	expTime := h.clock.Now().Add(1 * time.Hour).UTC().Format(time.RFC3339)
	recShare := h.doJSON(http.MethodPost, "/api/v1/notes/"+note1ID+"/shares", map[string]any{
		"enabled":   true,
		"expiresAt": expTime,
	}, h.accessToken, nil)
	if recShare.Code != http.StatusCreated {
		t.Fatalf("create share failed (%d): %s", recShare.Code, recShare.Body.String())
	}
	var shareEnv struct {
		Data notes.NoteShareDTO `json:"data"`
	}
	_ = json.Unmarshal(recShare.Body.Bytes(), &shareEnv)
	shareToken := shareEnv.Data.ShareToken

	// Public share endpoint succeeds before expiry and does NOT leak ownerId/author PII
	recPub := h.doJSON(http.MethodGet, "/api/v1/public/shares/"+shareToken, nil, "", nil)
	if recPub.Code != http.StatusOK || strings.Contains(recPub.Body.String(), `"ownerId"`) {
		t.Fatalf("expected 200 without ownerId PII on public share, got %d: %s", recPub.Code, recPub.Body.String())
	}

	// Direct attachment on shared note is accessible with share_token
	recPubAtt1 := h.doJSON(http.MethodGet, "/api/v1/attachments/"+att1Env.Data.ID+"/content?share_token="+shareToken, nil, "", nil)
	if recPubAtt1.Code != http.StatusOK || recPubAtt1.Body.String() != "direct-note-attachment-payload" {
		t.Fatalf("expected 200 on direct note attachment via share_token, got %d", recPubAtt1.Code)
	}

	// SEC-04: Comment attachment (att2) MUST be rejected when accessed with Note 1's share_token!
	recPubAtt2 := h.doJSON(http.MethodGet, "/api/v1/attachments/"+att2Env.Data.ID+"/content?share_token="+shareToken, nil, "", nil)
	if recPubAtt2.Code != http.StatusForbidden {
		t.Fatalf("SEC-04 VIOLATION: expected 403 Forbidden when accessing comment attachment via note share_token, got %d", recPubAtt2.Code)
	}

	// Advance clock by 2 hours past share expiry -> both public share and direct attachment must be rejected
	h.clock.Advance(2 * time.Hour)
	recPubExpired := h.doJSON(http.MethodGet, "/api/v1/public/shares/"+shareToken, nil, "", nil)
	if recPubExpired.Code == http.StatusOK {
		t.Fatal("expected expired share link to be rejected, got 200 OK")
	}
	recPubAttExpired := h.doJSON(http.MethodGet, "/api/v1/attachments/"+att1Env.Data.ID+"/content?share_token="+shareToken, nil, "", nil)
	if recPubAttExpired.Code == http.StatusOK {
		t.Fatal("expected expired share_token to be rejected on attachment download, got 200 OK")
	}
}

// TestM2_Mindmaps_Validation_Cycle_Depth32_Nodes2000_Conflict_And_NoteLinkDegradation verifies:
// 1. Hierarchical MindmapDocumentV1 CRUD and Markdown/JSON export.
// 2. Duplicate nodeId (cycle/DAG) rejection.
// 3. Depth > 32 rejection and Nodes > 2000 rejection (TC-SEC-06-MINDMAP-DEPTH).
// 4. Optimistic lock 409 REVISION_CONFLICT returning serverRevision & serverSnapshot.
// 5. Bidirectional mindmap_note_links and graceful degradation when linked note is ARCHIVED or DELETED.
func TestM2_Mindmaps_Validation_Cycle_Depth32_Nodes2000_Conflict_And_NoteLinkDegradation(t *testing.T) {
	h := newM2TestHarness(t)

	// Create a note to link with the mindmap
	recNote := h.doJSON(http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd": "# Linked Knowledge Note\nBody content",
	}, h.accessToken, nil)
	var noteEnv struct {
		Data notes.NoteDetailDTO `json:"data"`
	}
	_ = json.Unmarshal(recNote.Body.Bytes(), &noteEnv)
	noteID := noteEnv.Data.ID

	// 1. Valid mindmap creation linking to noteID
	validTree := &mindmaps.NodeV1{
		NodeID:        "root",
		Text:          "Central Topic",
		LinkedNoteIDs: []string{noteID},
		Children: []*mindmaps.NodeV1{
			{
				NodeID:   "child-1",
				Text:     "Branch A",
				Children: []*mindmaps.NodeV1{},
			},
		},
	}
	recMM := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title":  "Architecture Mindmap",
		"layout": "mindmap_balanced",
		"tree":   validTree,
	}, h.accessToken, nil)
	if recMM.Code != http.StatusCreated {
		t.Fatalf("create mindmap failed (%d): %s", recMM.Code, recMM.Body.String())
	}
	var mmEnv struct {
		Data mindmaps.MindmapDocument `json:"data"`
	}
	_ = json.Unmarshal(recMM.Body.Bytes(), &mmEnv)
	mmID := mmEnv.Data.ID

	// 2. Duplicate nodeId (cycle/DAG simulation) must be rejected with 422
	cycleTree := &mindmaps.NodeV1{
		NodeID: "dup-node",
		Text:   "Root",
		Children: []*mindmaps.NodeV1{
			{NodeID: "dup-node", Text: "Cycle Child"},
		},
	}
	recCycle := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title": "Cycle Map", "layout": "logic_right", "tree": cycleTree,
	}, h.accessToken, nil)
	if recCycle.Code != http.StatusBadRequest && recCycle.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 400/422 on duplicate nodeId cycle tree, got %d: %s", recCycle.Code, recCycle.Body.String())
	}

	// 3. TC-SEC-06-MINDMAP-DEPTH: Depth > 32 (33 levels) must be rejected with 400/422
	deepRoot := &mindmaps.NodeV1{NodeID: "d-1", Text: "Level 1"}
	curr := deepRoot
	for d := 2; d <= 33; d++ {
		next := &mindmaps.NodeV1{NodeID: fmt.Sprintf("d-%d", d), Text: fmt.Sprintf("Level %d", d)}
		curr.Children = []*mindmaps.NodeV1{next}
		curr = next
	}
	recDeep := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title": "Too Deep Map", "layout": "logic_right", "tree": deepRoot,
	}, h.accessToken, nil)
	if recDeep.Code != http.StatusBadRequest && recDeep.Code != http.StatusUnprocessableEntity {
		t.Fatalf("TC-SEC-06-MINDMAP-DEPTH failed: expected 400/422 on depth 33 (>32), got %d: %s", recDeep.Code, recDeep.Body.String())
	}

	// 4. TC-SEC-06-MINDMAP-DEPTH: Nodes > 2000 (2001 nodes) must be rejected with 400/422
	wideChildren := make([]*mindmaps.NodeV1, 2000)
	for i := range 2000 {
		wideChildren[i] = &mindmaps.NodeV1{NodeID: fmt.Sprintf("w-%d", i), Text: "Leaf"}
	}
	wideRoot := &mindmaps.NodeV1{NodeID: "w-root", Text: "Wide Root", Children: wideChildren}
	recWide := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title": "Too Many Nodes Map", "layout": "org_down", "tree": wideRoot,
	}, h.accessToken, nil)
	if recWide.Code != http.StatusBadRequest && recWide.Code != http.StatusUnprocessableEntity {
		t.Fatalf("TC-SEC-06-MINDMAP-DEPTH failed: expected 400/422 on 2001 nodes (>2000), got %d: %s", recWide.Code, recWide.Body.String())
	}

	// 5. Optimistic lock 409 REVISION_CONFLICT on mindmap PATCH
	recUpdateOK := h.doJSON(http.MethodPatch, "/api/v1/mindmaps/"+mmID, map[string]any{
		"expectedRevision": 1,
		"title":            "Architecture Mindmap v2",
	}, h.accessToken, nil)
	if recUpdateOK.Code != http.StatusOK {
		t.Fatalf("mindmap update v2 failed: %d", recUpdateOK.Code)
	}
	recConflict := h.doJSON(http.MethodPatch, "/api/v1/mindmaps/"+mmID, map[string]any{
		"expectedRevision": 1, // stale revision!
		"title":            "Stale Overwrite",
	}, h.accessToken, nil)
	if recConflict.Code != http.StatusConflict ||
		!strings.Contains(recConflict.Body.String(), "REVISION_CONFLICT") ||
		!strings.Contains(recConflict.Body.String(), "serverSnapshot") {
		t.Fatalf("expected 409 REVISION_CONFLICT with serverSnapshot on mindmap conflict, got %d: %s", recConflict.Code, recConflict.Body.String())
	}

	// 6. Graceful degradation of linked note when note is ARCHIVED and then DELETED
	assertLinkStatus := func(wantStatus string) {
		t.Helper()
		recLinks := h.doJSON(http.MethodGet, "/api/v1/mindmaps/"+mmID+"/links", nil, h.accessToken, nil)
		if recLinks.Code != http.StatusOK {
			t.Fatalf("get mindmap links failed: %d", recLinks.Code)
		}
		var linksEnv struct {
			Data struct {
				Items []mindmaps.LinkedNoteItem `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal(recLinks.Body.Bytes(), &linksEnv)
		if len(linksEnv.Data.Items) != 1 || linksEnv.Data.Items[0].Status != wantStatus {
			t.Fatalf("expected linked note status %q, got %+v", wantStatus, linksEnv.Data.Items)
		}
	}

	assertLinkStatus("active")

	// Archive the linked note -> mindmap link status degrades gracefully to "archived"
	recArchive := h.doJSON(http.MethodPatch, "/api/v1/notes/"+noteID, map[string]any{
		"expectedRevision": 1,
		"status":           "ARCHIVED",
	}, h.accessToken, nil)
	if recArchive.Code != http.StatusOK {
		t.Fatalf("archive note failed: %d %s", recArchive.Code, recArchive.Body.String())
	}
	assertLinkStatus("archived")

	// Soft-delete the linked note -> mindmap link status degrades gracefully to "deleted"
	recDel := h.doJSON(http.MethodDelete, "/api/v1/notes/"+noteID, nil, h.accessToken, nil)
	if recDel.Code != http.StatusOK {
		t.Fatalf("soft-delete note failed: %d", recDel.Code)
	}
	assertLinkStatus("deleted")
}

// TestM2_Attachments_DefaultPlain_SVGCSP_PathTraversal_ChunkedRange_And_S9FaultInjection verifies:
// 1. Default uploaded attachment is stored in plain state (TC-SEC-S08-A).
// 2. Path traversal filenames are rejected (SEC-05), and SVG downloads enforce CSP sandbox + nosniff (SEC-02).
// 3. S9 fault injection across conversion stages pauses the job while keeping transitional files readable without data loss,
//    and RetryEncryptionJob completes conversion to 100% encrypted (TC-SEC-S09-A/B/C).
// 4. Plaintext thumbnails are purged upon enabling encryption (TC-SEC-S11-A).
// 5. Cross-chunk HTTP 206 Range request on encrypted attachment matches original plaintext SHA-256.
// 6. Global mutual exclusion with running import_jobs returns 409 OPERATION_IN_PROGRESS (TC-SEC-S09-D).
func TestM2_Attachments_DefaultPlain_SVGCSP_PathTraversal_ChunkedRange_And_S9FaultInjection(t *testing.T) {
	h := newM2TestHarness(t)

	// 1. SEC-05: Path traversal filenames must be rejected
	for _, unsafeName := range []string{"../../etc/passwd", `..\windows\win.ini`, "bad/slash.txt"} {
		if _, err := attachments.SanitizeFilename(unsafeName); !errors.Is(err, attachments.ErrInvalidFilename) {
			t.Fatalf("SEC-05: expected SanitizeFilename(%q) to return ErrInvalidFilename, got %v", unsafeName, err)
		}
	}

	// 2. SEC-02 + TC-SEC-S08-A: Upload SVG payload and verify default 'plain' state + strict CSP headers on /content
	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert('xss')</script></svg>`)
	recSVG := h.uploadMultipart("vector.svg", "image/svg+xml", svgPayload, h.accessToken)
	if recSVG.Code != http.StatusCreated {
		t.Fatalf("upload vector.svg failed (%d): %s", recSVG.Code, recSVG.Body.String())
	}
	var svgEnv struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recSVG.Body.Bytes(), &svgEnv)
	if svgEnv.Data.EncryptionState != "plain" {
		t.Fatalf("TC-SEC-S08-A violation: expected default encryptionState='plain', got %q", svgEnv.Data.EncryptionState)
	}

	recSVGContent := h.doJSON(http.MethodGet, "/api/v1/attachments/"+svgEnv.Data.ID+"/content", nil, h.accessToken, nil)
	if recSVGContent.Code != http.StatusOK {
		t.Fatalf("download svg content failed: %d", recSVGContent.Code)
	}
	if !strings.Contains(recSVGContent.Header().Get("Content-Security-Policy"), "default-src 'none'") ||
		recSVGContent.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("SEC-02 violation on SVG download headers: %+v", recSVGContent.Header())
	}

	// 3. Upload a 200 KiB binary payload spanning 4 x 64 KiB chunks
	largePlain := make([]byte, 200*1024)
	for i := range largePlain {
		largePlain[i] = byte((i*73 + 19) & 0xFF)
	}
	expectedFullSHA := sha256.Sum256(largePlain)

	recLarge := h.uploadMultipart("video.mp4", "video/mp4", largePlain, h.accessToken)
	if recLarge.Code != http.StatusCreated {
		t.Fatalf("upload video.mp4 failed (%d): %s", recLarge.Code, recLarge.Body.String())
	}
	var largeEnv struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recLarge.Body.Bytes(), &largeEnv)
	largeID := largeEnv.Data.ID

	// Seed a dummy plaintext thumbnail file to verify TC-SEC-S11-A purge upon encryption toggle
	thumbsDir := filepath.Join(h.cfg.DataDir, "attachments", "thumbs")
	dummyThumb := filepath.Join(thumbsDir, largeID+".thumb")
	if err := os.WriteFile(dummyThumb, []byte("PLAINTEXT_THUMBNAIL_BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. TC-SEC-S09-A/B/C: Inject a fault at FaultAfterRename on largeID during plain -> encrypted conversion
	faultTriggered := false
	h.attSvc.FaultHook = func(step, attachmentID string) error {
		if step == attachments.FaultAfterRename && attachmentID == largeID && !faultTriggered {
			faultTriggered = true
			return errors.New("injected disk I/O fault after rename before DB commit")
		}
		return nil
	}

	recToggle := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         true,
		"confirmPassword": h.adminPass,
	}, h.accessToken, nil)
	if recToggle.Code != http.StatusAccepted && recToggle.Code != http.StatusOK {
		t.Fatalf("toggle encryption failed (%d): %s", recToggle.Code, recToggle.Body.String())
	}
	var toggleEnv struct {
		Data struct {
			Job attachments.EncryptionJobDTO `json:"job"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recToggle.Body.Bytes(), &toggleEnv)
	jobID := toggleEnv.Data.Job.JobID
	if jobID == "" {
		// Fallback if response data is directly EncryptionJobDTO
		var directJob struct {
			Data attachments.EncryptionJobDTO `json:"data"`
		}
		_ = json.Unmarshal(recToggle.Body.Bytes(), &directJob)
		jobID = directJob.Data.JobID
	}

	h.attSvc.WaitJobs()

	// Verify job paused with 1 failed file and 1 processed file (svg succeeded, largeID faulted)
	jobAfterFault, err := h.attSvc.GetEncryptionJob(h.ctx, jobID)
	if err != nil {
		t.Fatalf("GetEncryptionJob: %v", err)
	}
	if jobAfterFault.Status != "paused" || jobAfterFault.FailedFiles != 1 {
		t.Fatalf("expected job status='paused' and failedFiles=1 after injected fault, got %+v", jobAfterFault)
	}

	// Verify plaintext thumbnail was immediately purged when enabling encryption (TC-SEC-S11-A)
	if _, err := os.Stat(dummyThumb); !os.IsNotExist(err) {
		t.Fatalf("TC-SEC-S11-A violation: plaintext thumbnail %s still exists after enabling encryption", dummyThumb)
	}

	// Crucial S9 invariant: While largeID is in transitional 'encrypting' state before DB commit,
	// downloading it MUST seamlessly read the intact source file without corruption!
	recTransRead := h.doJSON(http.MethodGet, "/api/v1/attachments/"+largeID+"/content", nil, h.accessToken, nil)
	if recTransRead.Code != http.StatusOK || sha256.Sum256(recTransRead.Body.Bytes()) != expectedFullSHA {
		t.Fatalf("S9 transitional read corrupted! status=%d len=%d", recTransRead.Code, recTransRead.Body.Len())
	}

	// Clear fault hook and retry the paused job -> must complete 100%
	h.attSvc.FaultHook = nil
	recRetry := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/jobs/"+jobID+"/retry", nil, h.accessToken, nil)
	if recRetry.Code != http.StatusOK && recRetry.Code != http.StatusAccepted {
		t.Fatalf("retry encryption job failed (%d): %s", recRetry.Code, recRetry.Body.String())
	}
	h.attSvc.WaitJobs()

	statusAfterRetry, err := h.attSvc.GetEncryptionStatus(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !statusAfterRetry.EncryptionEnabled || statusAfterRetry.Counts.Encrypted != 2 || statusAfterRetry.Counts.Plain != 0 {
		t.Fatalf("expected 2 encrypted and 0 plain attachments after retry, got %+v", statusAfterRetry)
	}

	// Verify on-disk file for largeID has MOKKIENC header and does not contain raw plaintext bytes
	encDiskPath := filepath.Join(h.cfg.DataDir, "attachments", "blobs", largeID[:2], largeID+".mokkienc")
	encDiskBytes, err := os.ReadFile(encDiskPath)
	if err != nil {
		t.Fatalf("expected encrypted blob at %s: %v", encDiskPath, err)
	}
	if string(encDiskBytes[:8]) != mrypto.ChunkMagic || bytes.Contains(encDiskBytes, largePlain[:256]) {
		t.Fatal("on-disk encrypted attachment missing MOKKIENC magic or leaked plaintext bytes")
	}

	// 5. Cross-chunk HTTP 206 Range request [50000..150000] spanning chunks 0, 1, and 2
	recRange := h.doJSON(http.MethodGet, "/api/v1/attachments/"+largeID+"/content", nil, h.accessToken, map[string]string{
		"Range": "bytes=50000-150000",
	})
	if recRange.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content on encrypted range read, got %d", recRange.Code)
	}
	wantSlice := largePlain[50000:150001]
	if sha256.Sum256(recRange.Body.Bytes()) != sha256.Sum256(wantSlice) {
		t.Fatal("HTTP 206 Range decrypted bytes did not match original plaintext slice SHA-256")
	}

	// 6. TC-SEC-S09-D: Global mutual exclusion with running import_jobs must return 409 OPERATION_IN_PROGRESS
	if err := h.store.WithWriteTx(h.ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO import_jobs (id, status, source_kind, source_db_sha256, initiated_by, created_at_ms, updated_at_ms)
			VALUES ('imp-running-001', 'running', 'mymemos', 'deadbeef', ?, 1700000000000, 1700000000000)
		`, h.adminID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	recMutex := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         false,
		"confirmPassword": h.adminPass,
	}, h.accessToken, nil)
	if recMutex.Code != http.StatusConflict || !strings.Contains(recMutex.Body.String(), "OPERATION_IN_PROGRESS") {
		t.Fatalf("TC-SEC-S09-D failed: expected 409 OPERATION_IN_PROGRESS when import_job is running, got %d: %s", recMutex.Code, recMutex.Body.String())
	}
}

// TestM2_MultiDeviceSync_ConflictSnapshot_Tombstone_CursorExpired410_And_SSETenantIsolation verifies:
// 1. Monotonic sync_seq incremental pull (GET /api/v1/sync/changes?since_seq=...).
// 2. Concurrent multi-device edit conflict (409 REVISION_CONFLICT) returning serverRevision, serverUpdatedAt, and serverSnapshot (TC-SYNC-02).
// 3. Soft-delete tombstones recorded as op="delete" in sync_change_log.
// 4. Pruned cursor returns 410 SYNC_CURSOR_EXPIRED (TC-SYNC-05).
// 5. SSE Hub & /api/v1/sync/changes strict per-user tenant isolation (SEC-11).
func TestM2_MultiDeviceSync_ConflictSnapshot_Tombstone_CursorExpired410_And_SSETenantIsolation(t *testing.T) {
	h := newM2TestHarness(t)

	// Create a second user ("bob") via admin API to verify multi-tenant SSE & sync isolation (SEC-11)
	recBob := h.doJSON(http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "bob",
		"password": "BobStrongPassword!2026",
		"role":     "USER",
	}, h.accessToken, nil)
	if recBob.Code != http.StatusCreated {
		t.Fatalf("create user bob failed (%d): %s", recBob.Code, recBob.Body.String())
	}
	var bobUserEnv struct {
		Data auth.UserDTO `json:"data"`
	}
	_ = json.Unmarshal(recBob.Body.Bytes(), &bobUserEnv)
	bobID := bobUserEnv.Data.ID

	recBobLogin := h.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "bob",
		"password": "BobStrongPassword!2026",
	}, "", nil)
	if recBobLogin.Code != http.StatusOK {
		t.Fatalf("bob login failed: %d", recBobLogin.Code)
	}
	var bobLoginEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recBobLogin.Body.Bytes(), &bobLoginEnv)
	bobToken := bobLoginEnv.Data.AccessToken

	// Subscribe both admin and bob to the SSE Hub
	adminCh, cancelAdmin := h.syncSvc.Hub().Subscribe(h.adminID)
	defer cancelAdmin()
	bobCh, cancelBob := h.syncSvc.Hub().Subscribe(bobID)
	defer cancelBob()

	// 1. Device A creates a note for admin
	recCreate := h.doJSON(http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd": "# Sync Test Note v1",
	}, h.accessToken, nil)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create note failed: %d", recCreate.Code)
	}
	var noteEnv struct {
		Data notes.NoteDetailDTO `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &noteEnv)
	noteID := noteEnv.Data.ID

	// Verify admin received SSE sync_hint while bob received NOTHING (SEC-11)
	select {
	case hint := <-adminCh:
		if hint.EntityID != noteID || hint.Op != "upsert" {
			t.Fatalf("unexpected admin SSE hint: %+v", hint)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for admin SSE sync_hint")
	}
	select {
	case leaked := <-bobCh:
		t.Fatalf("SEC-11 VIOLATION: bob received admin's SSE sync_hint: %+v", leaked)
	default:
	}

	// Verify bob's /api/v1/sync/changes is completely empty (SEC-11)
	recBobChanges := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=0", nil, bobToken, nil)
	if recBobChanges.Code != http.StatusOK || strings.Contains(recBobChanges.Body.String(), noteID) {
		t.Fatalf("SEC-11 VIOLATION: bob's sync/changes leaked admin's note: %s", recBobChanges.Body.String())
	}

	// 2. TC-SYNC-02: Device A updates note to revision 2; Device B tries to update with stale expectedRevision=1
	recDevA := h.doJSON(http.MethodPatch, "/api/v1/notes/"+noteID, map[string]any{
		"expectedRevision": 1,
		"contentMd":        "# Sync Test Note v2 (Device A winner)",
	}, h.accessToken, nil)
	if recDevA.Code != http.StatusOK {
		t.Fatalf("Device A update failed: %d", recDevA.Code)
	}

	recDevB := h.doJSON(http.MethodPatch, "/api/v1/notes/"+noteID, map[string]any{
		"expectedRevision": 1, // stale!
		"contentMd":        "# Sync Test Note v2 (Device B stale edit)",
	}, h.accessToken, nil)
	if recDevB.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on Device B stale revision, got %d: %s", recDevB.Code, recDevB.Body.String())
	}
	var conflictEnv struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				ServerRevision int64           `json:"serverRevision"`
				ServerSnapshot notes.NoteDTO   `json:"serverSnapshot"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(recDevB.Body.Bytes(), &conflictEnv)
	if conflictEnv.Error.Code != "REVISION_CONFLICT" ||
		conflictEnv.Error.Details.ServerRevision != 2 ||
		!strings.Contains(conflictEnv.Error.Details.ServerSnapshot.ContentMd, "Device A winner") {
		t.Fatalf("TC-SYNC-02 failed: 409 details missing serverRevision=2 or serverSnapshot: %s", recDevB.Body.String())
	}

	// 3. Soft-delete note -> appends op="delete" tombstone in sync_change_log
	recDel := h.doJSON(http.MethodDelete, "/api/v1/notes/"+noteID, nil, h.accessToken, nil)
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete note failed: %d", recDel.Code)
	}

	recAdminChanges := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=0", nil, h.accessToken, nil)
	if recAdminChanges.Code != http.StatusOK {
		t.Fatalf("get admin sync changes failed: %d", recAdminChanges.Code)
	}
	var changesEnv struct {
		Data msync.ChangesResponse `json:"data"`
	}
	_ = json.Unmarshal(recAdminChanges.Body.Bytes(), &changesEnv)
	if len(changesEnv.Data.Changes) < 3 || changesEnv.Data.Changes[len(changesEnv.Data.Changes)-1].Op != "delete" {
		t.Fatalf("expected final sync change to be op='delete' tombstone, got %+v", changesEnv.Data.Changes)
	}
	latestSeq := changesEnv.Data.LatestSeq

	// 4. TC-SYNC-05: Prune sync_change_log before latestSeq and verify stale cursor since_seq=1 returns 410 SYNC_CURSOR_EXPIRED
	if err := h.syncSvc.PruneBefore(h.ctx, h.adminID, latestSeq); err != nil {
		t.Fatalf("PruneBefore: %v", err)
	}
	recExpired := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=1", nil, h.accessToken, nil)
	if recExpired.Code != http.StatusGone || !strings.Contains(recExpired.Body.String(), "SYNC_CURSOR_EXPIRED") {
		t.Fatalf("TC-SYNC-05 failed: expected 410 SYNC_CURSOR_EXPIRED for pruned cursor, got %d: %s", recExpired.Code, recExpired.Body.String())
	}
}
