package attachments

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func setupAttachmentsEnv(t *testing.T) (*Service, *db.Store, string, string) {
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
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	tok, _ := authSvc.EnsureBootstrapRow(ctx, "")
	const adminPass = "AdminStrong#2026!"
	initRes, err := authSvc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: tok, Username: "admin01", Password: adminPass, InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "test", true)
	if err != nil {
		t.Fatal(err)
	}
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	svc, err := NewService(store, cfg, &keys, authSvc, syncSvc, fc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		svc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	})
	return svc, store, initRes.User.ID, adminPass
}

func TestAttachmentsDefaultPlainS9FaultInjectionRangeAndSVGCSP(t *testing.T) {
	ctx := context.Background()
	svc, store, ownerID, adminPass := setupAttachmentsEnv(t)

	// 1. Path traversal filename MUST be rejected (SEC-05).
	if _, err := svc.UploadDirect(ctx, ownerID, "../../etc/passwd", "text/plain", strings.NewReader("nope"), true); !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("expected ErrInvalidFilename on traversal, got %v", err)
	}

	// 2. Default upload is plain (DEC-008 / TC-SEC-S08-A) with >150 KiB payload for multi-chunk Range verification.
	payload := make([]byte, 160*1024+123)
	copy(payload, []byte("MOKKINOTE_ATTACHMENT_CANARY_PLAINTEXT_MARKER"))
	_, _ = rand.Read(payload[64:])
	sum := sha256.Sum256(payload)
	expectedSHA := hex.EncodeToString(sum[:])

	att, err := svc.UploadDirect(ctx, ownerID, "sample.bin", "application/octet-stream", bytes.NewReader(payload), false)
	if err != nil {
		t.Fatal(err)
	}
	if att.EncryptionState != "plain" || att.PlainSHA256 != expectedSHA {
		t.Fatalf("expected default plain state + matching SHA, got %+v", att)
	}

	// 3. SVG upload gets strict Content-Security-Policy: default-src 'none' + nosniff (SEC-02).
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	svgAtt, err := svc.UploadDirect(ctx, ownerID, "icon.svg", "image/svg+xml", bytes.NewReader(svgData), false)
	if err != nil {
		t.Fatal(err)
	}
	svgRec := httptest.NewRecorder()
	svgReq := httptest.NewRequest("GET", "/api/v1/attachments/"+svgAtt.ID+"/content", nil)
	if err := svc.ServeAttachmentContent(ctx, svgRec, svgReq, svgAtt.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svgRec.Header().Get("Content-Security-Policy"), "default-src 'none'") || svgRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing SVG CSP/nosniff headers: csp=%q nosniff=%q", svgRec.Header().Get("Content-Security-Policy"), svgRec.Header().Get("X-Content-Type-Options"))
	}

	// Create a dummy plaintext thumbnail to verify S11 purge on enabling encryption.
	dummyThumb := filepath.Join(svc.thumbsDir, att.ID+".thumb")
	_ = os.WriteFile(dummyThumb, []byte("plain-thumb"), 0o600)

	// 4. S9 Fault Injection (TC-SEC-S09-A/B): inject crash right after FaultAfterRename (before SQLite COMMIT)!
	faultTriggered := false
	svc.FaultHook = func(step, attachmentID string) error {
		if step == FaultAfterRename && attachmentID == att.ID && !faultTriggered {
			faultTriggered = true
			return errors.New("simulated crash before DB commit")
		}
		return nil
	}
	job1, err := svc.ToggleEncryption(ctx, ownerID, true, adminPass)
	if err != nil {
		t.Fatal(err)
	}
	svc.WaitJobs()

	job1After, err := svc.GetEncryptionJob(ctx, job1.JobID)
	if err != nil || job1After.Status != "paused" || job1After.FailedFiles != 1 {
		t.Fatalf("expected paused job with 1 failed file after fault injection, got %+v err=%v", job1After, err)
	}
	// Crucial S9 invariant: during paused/encrypting state, att MUST STILL be 100% readable with original SHA-256!
	midRec := httptest.NewRecorder()
	midReq := httptest.NewRequest("GET", "/api/v1/attachments/"+att.ID+"/content", nil)
	if err := svc.ServeAttachmentContent(ctx, midRec, midReq, att.ID); err != nil {
		t.Fatalf("read during encrypting transition failed: %v", err)
	}
	if !bytes.Equal(midRec.Body.Bytes(), payload) {
		t.Fatal("attachment bytes corrupted during interrupted encrypting transition!")
	}

	// Clear fault hook and resume job via RetryEncryptionJob -> MUST complete cleanly!
	svc.FaultHook = nil
	if _, err := svc.RetryEncryptionJob(ctx, ownerID, job1.JobID); err != nil {
		t.Fatal(err)
	}
	svc.WaitJobs()

	jobResumed, _ := svc.GetEncryptionJob(ctx, job1.JobID)
	if jobResumed.Status != "completed" || jobResumed.FailedFiles != 0 {
		t.Fatalf("expected completed job after retry, got %+v", jobResumed)
	}

	// Verify disk file is encrypted (MOKKIENC header, zero plaintext canary) AND plaintext thumbnail purged (TC-SEC-S11-A).
	attEnc, err := svc.GetAttachment(ctx, ownerID, att.ID)
	if err != nil || attEnc.EncryptionState != "encrypted" {
		t.Fatalf("expected encryption_state=encrypted, got %+v err=%v", attEnc, err)
	}
	stStored, _ := svc.loadStoredAttachment(ctx, att.ID)
	absEnc, _ := svc.resolveSafeBlobPath(stStored.storagePath)
	rawDisk, err := os.ReadFile(absEnc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(rawDisk, []byte(mrypto.ChunkMagic)) || bytes.Contains(rawDisk, []byte("MOKKINOTE_ATTACHMENT_CANARY")) {
		t.Fatal("encrypted blob on disk invalid or leaked plaintext canary!")
	}
	if _, err := os.Stat(dummyThumb); !os.IsNotExist(err) {
		t.Fatal("plaintext thumbnail was NOT purged when encryption enabled (TC-SEC-S11-A)")
	}

	// 5. HTTP 206 Range across 64 KiB chunk boundary on encrypted attachment!
	rangeRec := httptest.NewRecorder()
	rangeReq := httptest.NewRequest("GET", "/api/v1/attachments/"+att.ID+"/content", nil)
	rangeReq.Header.Set("Range", "bytes=60000-135000")
	if err := svc.ServeAttachmentContent(ctx, rangeRec, rangeReq, att.ID); err != nil {
		t.Fatal(err)
	}
	if rangeRec.Code != http.StatusPartialContent || !bytes.Equal(rangeRec.Body.Bytes(), payload[60000:135001]) {
		t.Fatalf("encrypted 206 Range mismatch: status=%d len=%d", rangeRec.Code, rangeRec.Body.Len())
	}

	// 6. Global mutual exclusion with running import_jobs (TC-SEC-S09-D -> ErrOperationInProgress).
	err = store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO import_jobs (id, source_kind, status, initiated_by, created_at_ms, updated_at_ms)
			VALUES ('imp-running-1', 'mymemos', 'running', ?, 1700000000000, 1700000000000)
		`, ownerID)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ToggleEncryption(ctx, ownerID, false, adminPass); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("expected ErrOperationInProgress while import_job running, got %v", err)
	}
}
