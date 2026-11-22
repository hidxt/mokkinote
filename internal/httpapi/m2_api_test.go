package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func TestM2EndToEndNotesAttachmentsMindmapsSyncAnd2FACompat(t *testing.T) {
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
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	setupToken, _ := authSvc.EnsureBootstrapRow(ctx, "")
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	notesSvc := notes.NewService(store, authSvc, syncSvc, fc)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, fc)
	if err != nil {
		t.Fatal(err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, fc)
	defer func() {
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	}()

	srv := NewServerWithServices(cfg, authSvc, Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	// Bootstrap admin.
	initRec := doJSONReq(srv, "POST", "/api/v1/bootstrap/init", map[string]any{
		"setupToken": setupToken, "username": "owner", "password": "OwnerStrong#2026!", "instanceTimezone": "Asia/Shanghai",
	}, nil, nil)
	if initRec.Code != http.StatusCreated {
		t.Fatalf("bootstrap init %d: %s", initRec.Code, initRec.Body.String())
	}
	var initEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initEnv)
	authHdr := map[string]string{"Authorization": "Bearer " + initEnv.Data.AccessToken}

	// 1. Verify @architect #59 fix: /api/v1/auth/2fa/verify accepts frontend { challengeToken, totpCode }!
	setupRec := doJSONReq(srv, "POST", "/api/v1/auth/2fa/setup", nil, authHdr, nil)
	var setupEnv struct {
		Data struct {
			Secret string `json:"secret"`
		} `json:"data"`
	}
	_ = json.Unmarshal(setupRec.Body.Bytes(), &setupEnv)
	c1, _ := totp.GenerateCodeCustom(setupEnv.Data.Secret, fc.Now(), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if en := doJSONReq(srv, "POST", "/api/v1/auth/2fa/enable", map[string]any{"code": c1}, authHdr, nil); en.Code != http.StatusOK {
		t.Fatalf("enable 2fa %d: %s", en.Code, en.Body.String())
	}
	fc.Advance(30 * time.Second)
	login428 := doJSONReq(srv, "POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "OwnerStrong#2026!"}, nil, nil)
	if login428.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428, got %d", login428.Code)
	}
	var chEnv struct {
		Error struct {
			Details struct {
				ChallengeToken string `json:"challengeToken"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(login428.Body.Bytes(), &chEnv)
	c2, _ := totp.GenerateCodeCustom(setupEnv.Data.Secret, fc.Now(), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	verRec := doJSONReq(srv, "POST", "/api/v1/auth/2fa/verify", map[string]any{
		"challengeToken": chEnv.Error.Details.ChallengeToken,
		"totpCode":       c2,
	}, nil, nil)
	if verRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on frontend {challengeToken, totpCode} payload, got %d: %s", verRec.Code, verRec.Body.String())
	}

	// 2. Upload attachment via multipart -> link to note -> share note -> verify public share & SEC-04 attachment access.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "hello.txt")
	_, _ = fw.Write([]byte("shared attachment bytes"))
	_ = mw.Close()
	upReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/attachments", &mp)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("Authorization", "Bearer "+initEnv.Data.AccessToken)
	upRec := httptest.NewRecorder()
	srv.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload attachment %d: %s", upRec.Code, upRec.Body.String())
	}
	var attEnv struct {
		Data struct {
			ID              string `json:"id"`
			EncryptionState string `json:"encryptionState"`
		} `json:"data"`
	}
	_ = json.Unmarshal(upRec.Body.Bytes(), &attEnv)
	if attEnv.Data.EncryptionState != "plain" {
		t.Fatalf("expected default plain attachment, got %s", attEnv.Data.EncryptionState)
	}

	// Upload a SECOND unlinked attachment to test SEC-04 share isolation.
	var mp2 bytes.Buffer
	mw2 := multipart.NewWriter(&mp2)
	fw2, _ := mw2.CreateFormFile("file", "private.txt")
	_, _ = fw2.Write([]byte("private unlinked bytes"))
	_ = mw2.Close()
	upReq2 := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/attachments", &mp2)
	upReq2.Header.Set("Content-Type", mw2.FormDataContentType())
	upReq2.Header.Set("Authorization", "Bearer "+initEnv.Data.AccessToken)
	upRec2 := httptest.NewRecorder()
	srv.ServeHTTP(upRec2, upReq2)
	var attEnv2 struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(upRec2.Body.Bytes(), &attEnv2)

	// Create note with Idempotency-Key + attached hello.txt.
	idemHdr := map[string]string{"Authorization": "Bearer " + initEnv.Data.AccessToken, "Idempotency-Key": "create-n1"}
	nRec1 := doJSONReq(srv, "POST", "/api/v1/notes", map[string]any{
		"contentMd":     "# Hello World #m2",
		"attachmentIds": []string{attEnv.Data.ID},
	}, idemHdr, nil)
	if nRec1.Code != http.StatusCreated {
		t.Fatalf("create note %d: %s", nRec1.Code, nRec1.Body.String())
	}
	// Replay same Idempotency-Key returns same note ID.
	nRec2 := doJSONReq(srv, "POST", "/api/v1/notes", map[string]any{
		"contentMd":     "# Hello World #m2",
		"attachmentIds": []string{attEnv.Data.ID},
	}, idemHdr, nil)
	if nRec2.Code != http.StatusCreated || nRec1.Body.String() != nRec2.Body.String() {
		t.Fatalf("idempotency replay mismatch: %d vs %d", nRec1.Code, nRec2.Code)
	}
	var noteEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(nRec1.Body.Bytes(), &noteEnv)

	// Share note and check SEC-04: direct attachment allowed, unlinked private attachment FORBIDDEN (403)!
	shRec := doJSONReq(srv, "POST", "/api/v1/notes/"+noteEnv.Data.ID+"/shares", map[string]any{"enabled": true}, authHdr, nil)
	if shRec.Code != http.StatusCreated {
		t.Fatalf("create share %d: %s", shRec.Code, shRec.Body.String())
	}
	var shEnv struct {
		Data struct {
			ShareToken string `json:"shareToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(shRec.Body.Bytes(), &shEnv)
	pubAllowed := doJSONReq(srv, "GET", "/api/v1/attachments/"+attEnv.Data.ID+"/content?share_token="+shEnv.Data.ShareToken, nil, nil, nil)
	if pubAllowed.Code != http.StatusOK || pubAllowed.Body.String() != "shared attachment bytes" {
		t.Fatalf("expected 200 on shared direct attachment, got %d", pubAllowed.Code)
	}
	pubDenied := doJSONReq(srv, "GET", "/api/v1/attachments/"+attEnv2.Data.ID+"/content?share_token="+shEnv.Data.ShareToken, nil, nil, nil)
	if pubDenied.Code != http.StatusForbidden {
		t.Fatalf("SEC-04 VIOLATION: expected 403 on unlinked attachment via share_token, got %d", pubDenied.Code)
	}

	// 3. Mindmap create + sync/changes verification.
	mmRec := doJSONReq(srv, "POST", "/api/v1/mindmaps", map[string]any{
		"title":  "M2 Map",
		"layout": "mindmap_balanced",
		"tree": map[string]any{
			"nodeId": "r1", "text": "Root", "collapsed": false, "linkedNoteIds": []string{noteEnv.Data.ID}, "children": []any{},
		},
	}, authHdr, nil)
	if mmRec.Code != http.StatusCreated {
		t.Fatalf("create mindmap %d: %s", mmRec.Code, mmRec.Body.String())
	}
	syncRec := doJSONReq(srv, "GET", "/api/v1/sync/changes?since_seq=0", nil, authHdr, nil)
	if syncRec.Code != http.StatusOK || !strings.Contains(syncRec.Body.String(), `"mindmap"`) || !strings.Contains(syncRec.Body.String(), `"note"`) {
		t.Fatalf("sync/changes missing expected entities: %d %s", syncRec.Code, syncRec.Body.String())
	}

	// 4. Admin settings rejects additionalScript (DEC-009) and updates timezone cleanly.
	badSet := doJSONReq(srv, "PATCH", "/api/v1/admin/settings", map[string]any{
		"additionalScript": "<script>alert(1)</script>",
	}, authHdr, nil)
	if badSet.Code != http.StatusBadRequest {
		t.Fatalf("DEC-009: expected 400 rejecting additionalScript, got %d", badSet.Code)
	}
	goodSet := doJSONReq(srv, "PATCH", "/api/v1/admin/settings", map[string]any{
		"siteTitle":        "MokkiNote Custom",
		"instanceTimezone": "America/New_York",
	}, authHdr, nil)
	if goodSet.Code != http.StatusOK || !strings.Contains(goodSet.Body.String(), `"America/New_York"`) {
		t.Fatalf("admin settings update failed: %d %s", goodSet.Code, goodSet.Body.String())
	}
}
