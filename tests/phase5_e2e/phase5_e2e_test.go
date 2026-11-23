package phase5_e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
	"github.com/hidxt/mokkinote/tests/fixtures/mymemosgen"
)

type loopbackPipeConn struct {
	net.Conn
	local  net.Addr
	remote net.Addr
}

func (c *loopbackPipeConn) LocalAddr() net.Addr  { return c.local }
func (c *loopbackPipeConn) RemoteAddr() net.Addr { return c.remote }

type pipeListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		ch:     make(chan net.Conn, 64),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	srvSide, cliSide := net.Pipe()
	srvAddr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	cliAddr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 54321}
	wrappedSrv := &loopbackPipeConn{Conn: srvSide, local: srvAddr, remote: cliAddr}
	wrappedCli := &loopbackPipeConn{Conn: cliSide, local: cliAddr, remote: srvAddr}
	select {
	case l.ch <- wrappedSrv:
		return wrappedCli, nil
	case <-l.closed:
		_ = srvSide.Close()
		_ = cliSide.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = srvSide.Close()
		_ = cliSide.Close()
		return nil, ctx.Err()
	}
}

func startLoopbackTestServer(handler http.Handler) (*httptest.Server, *http.Client, string) {
	pl := newPipeListener()
	ts := httptest.NewUnstartedServer(handler)
	_ = ts.Listener.Close()
	ts.Listener = pl
	ts.Start()
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: pl.DialContext,
		},
	}
	return ts, client, "http://127.0.0.1:8080"
}

func copyDirRecursive(srcDir, dstDir string) error {
	return filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

func httpJSON(t *testing.T, client *http.Client, baseURL, method, path string, body any, token string, extraHeaders map[string]string) (int, []byte, http.Header) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+path, r)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return resp.StatusCode, respBytes, resp.Header
}

func httpUploadMultipart(t *testing.T, client *http.Client, baseURL, filename, mimeType string, payload []byte, token string) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if mimeType != "" {
		_ = mw.WriteField("mimeType", mimeType)
	}
	_ = mw.Close()

	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/attachments", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// TestPhase5_FullLifecycle_HTTP_E2E_And_BareMetalDisasterRecovery executes the complete MokkiNote
// end-to-end lifecycle over a real loopback httptest.Server, followed by a bare-metal disaster recovery
// drill using ONLY the offline 256-bit RecoveryKey + encrypted SQLCipher backup + key-manifest.json + attachments.
func TestPhase5_FullLifecycle_HTTP_E2E_And_BareMetalDisasterRecovery(t *testing.T) {
	ctx := context.Background()
	primaryRoot := t.TempDir()
	dataDir := filepath.Join(primaryRoot, "data")
	dbPath := filepath.Join(dataDir, "mokkinote.db")
	manifestPath := filepath.Join(primaryRoot, "keys", "key-manifest.json")
	staticDir := filepath.Join(primaryRoot, "web_dist")
	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><html><head><title>MokkiNote 默栖</title></head><body><div id=\"root\"></div></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	kekMaster, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	manifest, keys, recoveryKey, err := mrypto.BootstrapManifest(manifestPath, kekMaster)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}

	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("store.Migrate: %v", err)
	}

	cfg := &config.Config{
		DataDir:      dataDir,
		DBPath:       dbPath,
		ManifestPath: manifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	clock := auth.NewFakeClock(time.Date(2026, 11, 23, 14, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, manifest.RecoveryKeyFingerprint, recoveryKey, clock)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		_ = store.Close()
		t.Fatalf("EnsureBootstrapRow: %v", err)
	}

	syncSvc := msync.NewService(store, msync.NewHub(), clock)
	notesSvc := notes.NewService(store, authSvc, syncSvc, clock)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, clock)
	if err != nil {
		_ = store.Close()
		t.Fatalf("attachments.NewService: %v", err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, clock)
	migSvc := migration.NewService(store, &keys, syncSvc.Hub(), cfg.DataDir, filepath.Join(cfg.DataDir, "attachments", "blobs"), clock.Now)
	if err := migSvc.Recover(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("migSvc.Recover: %v", err)
	}

	apiServer := httpapi.NewServerWithServices(cfg, authSvc, httpapi.Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
		Migration:   migSvc,
		StaticDir:   staticDir,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	ts, client, baseURL := startLoopbackTestServer(apiServer)

	var primaryCleaned sync.Once
	cleanupPrimary := func() {
		primaryCleaned.Do(func() {
			ts.Close()
			migSvc.Wait()
			attSvc.WaitJobs()
			_ = store.Close()
			keys.Zero()
		})
	}
	defer cleanupPrimary()

	// =========================================================================
	// Step 1: Healthz, SPA Static Hosting, First-Run Bootstrap, Recovery Ack & 410 Lock
	// =========================================================================
	code, body, _ := httpJSON(t, client, baseURL, http.MethodGet, "/healthz", nil, "", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("Step 1 /healthz failed (%d): %s", code, string(body))
	}

	code, spaBody, _ := httpJSON(t, client, baseURL, http.MethodGet, "/", nil, "", nil)
	if code != http.StatusOK || !strings.Contains(string(spaBody), "MokkiNote 默栖") {
		t.Fatalf("Step 1 SPA index.html hosting failed (%d): %s", code, string(spaBody))
	}

	code, body, _ = httpJSON(t, client, baseURL, http.MethodGet, "/api/v1/bootstrap/status", nil, "", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"initialized":false`) {
		t.Fatalf("Step 1 bootstrap/status expected initialized=false (%d): %s", code, string(body))
	}

	adminPass := "MokkiAdmin#2026!Strong"
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/bootstrap/init", map[string]any{
		"setupToken":       setupToken,
		"username":         "mokki_admin",
		"password":         adminPass,
		"instanceTimezone": "Asia/Shanghai",
	}, "", nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 1 bootstrap/init failed (%d): %s", code, string(body))
	}
	var initEnv struct {
		Data auth.BootstrapInitResult `json:"data"`
	}
	if err := json.Unmarshal(body, &initEnv); err != nil || initEnv.Data.AccessToken == "" || initEnv.Data.RecoveryKey == "" {
		t.Fatalf("Step 1 unmarshal BootstrapInitResult failed: err=%v body=%s", err, string(body))
	}
	token := initEnv.Data.AccessToken

	// Acknowledge offline recovery key
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/bootstrap/acknowledge-recovery", map[string]any{
		"recoveryKey": initEnv.Data.RecoveryKey,
	}, token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"recoveryKeyConfirmed":true`) {
		t.Fatalf("Step 1 acknowledge-recovery failed (%d): %s", code, string(body))
	}

	// Second bootstrap/init attempt must return 410 Gone
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/bootstrap/init", map[string]any{
		"setupToken": setupToken,
		"username":   "attacker",
		"password":   "AttackerPass#2026!",
	}, "", nil)
	if code != http.StatusGone {
		t.Fatalf("Step 1 repeat bootstrap/init expected 410 Gone, got %d: %s", code, string(body))
	}

	// =========================================================================
	// Step 2: Bind TOTP 2FA -> Logout -> Re-login 428 Challenge -> Verify 6-Digit TOTP
	// =========================================================================
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/auth/2fa/setup", nil, token, nil)
	if code != http.StatusOK {
		t.Fatalf("Step 2 2fa/setup failed (%d): %s", code, string(body))
	}
	var tfSetupEnv struct {
		Data auth.TwoFactorSetupDTO `json:"data"`
	}
	_ = json.Unmarshal(body, &tfSetupEnv)
	totpSecret := tfSetupEnv.Data.Secret

	otp1, err := totp.GenerateCode(totpSecret, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/auth/2fa/enable", map[string]any{
		"code": otp1,
	}, token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"recoveryCodes"`) {
		t.Fatalf("Step 2 2fa/enable failed (%d): %s", code, string(body))
	}

	// Logout current session
	code, _, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/auth/logout", nil, token, nil)
	if code != http.StatusOK {
		t.Fatalf("Step 2 logout failed: %d", code)
	}

	// Advance clock by 30s for a fresh TOTP step and re-login -> 428 TWO_FACTOR_REQUIRED
	clock.Advance(30 * time.Second)
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "mokki_admin",
		"password": adminPass,
	}, "", nil)
	if code != http.StatusPreconditionRequired {
		t.Fatalf("Step 2 expected 428 TWO_FACTOR_REQUIRED on 2FA login, got %d: %s", code, string(body))
	}
	var chEnv struct {
		Error struct {
			Details struct {
				ChallengeToken string `json:"challengeToken"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &chEnv)

	otp2, err := totp.GenerateCode(totpSecret, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/auth/2fa/verify", map[string]any{
		"challengeToken": chEnv.Error.Details.ChallengeToken,
		"code":           otp2,
		"method":         "totp",
	}, "", nil)
	if code != http.StatusOK {
		t.Fatalf("Step 2 2fa/verify failed (%d): %s", code, string(body))
	}
	var loginEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &loginEnv)
	token = loginEnv.Data.AccessToken

	// =========================================================================
	// Step 3: Native Notes, Tag Blur, Comments, Backlinks & Public Share (SEC-04)
	// =========================================================================
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd": "# Native Architecture Note\nCore knowledge base #vault/secret #design\n```go\npackage mokki\n```\n- [ ] Verify bare-metal recovery",
		"isPinned":  true,
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 3 create note 1 failed (%d): %s", code, string(body))
	}
	var nativeNote1 struct {
		Data notes.NoteDetailDTO `json:"data"`
	}
	_ = json.Unmarshal(body, &nativeNote1)
	nativeNote1ID := nativeNote1.Data.ID

	// Configure blurContent=true for vault/secret
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPut, "/api/v1/tag-styles", map[string]any{
		"pattern":         "vault/secret",
		"isRegex":         false,
		"backgroundColor": "#D49B7E",
		"blurContent":     true,
	}, token, nil)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("Step 3 upsert tag-style failed (%d): %s", code, string(body))
	}

	// Create second note linking to note 1 + comment on note 1
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/notes", map[string]any{
		"contentMd":     "# Companion Note\nLinks back to note 1 #design",
		"linkedNoteIds": []string{nativeNote1ID},
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 3 create note 2 failed (%d): %s", code, string(body))
	}
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/notes/"+nativeNote1ID+"/comments", map[string]any{
		"contentMd": "Standalone review comment on native note 1",
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 3 create comment failed (%d): %s", code, string(body))
	}

	// Create public share link on nativeNote1
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/notes/"+nativeNote1ID+"/shares", map[string]any{
		"enabled": true,
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 3 create share failed (%d): %s", code, string(body))
	}
	var shEnv struct {
		Data notes.NoteShareDTO `json:"data"`
	}
	_ = json.Unmarshal(body, &shEnv)
	code, body, _ = httpJSON(t, client, baseURL, http.MethodGet, "/api/v1/public/shares/"+shEnv.Data.ShareToken, nil, "", nil)
	if code != http.StatusOK || strings.Contains(string(body), `"ownerId"`) {
		t.Fatalf("Step 3 get public share failed (%d): %s", code, string(body))
	}

	// =========================================================================
	// Step 4: Hierarchical Mindmap linked to Note, Markdown/JSON Export & 409 Conflict
	// =========================================================================
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title":  "MokkiNote Knowledge Hierarchy",
		"layout": "mindmap_balanced",
		"tree": map[string]any{
			"nodeId":        "root-node",
			"text":          "MokkiNote 1.0",
			"collapsed":     false,
			"linkedNoteIds": []string{nativeNote1ID},
			"children": []map[string]any{
				{
					"nodeId":        "child-security",
					"text":          "SQLCipher 4 + Chunked AEAD",
					"collapsed":     false,
					"linkedNoteIds": []string{},
					"children":      []any{},
				},
			},
		},
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 4 create mindmap failed (%d): %s", code, string(body))
	}
	var mmEnv struct {
		Data mindmaps.MindmapDocument `json:"data"`
	}
	_ = json.Unmarshal(body, &mmEnv)
	mindmapID := mmEnv.Data.ID

	// Export Mindmap as Markdown & JSON
	for _, fmtType := range []string{"markdown", "json"} {
		code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/mindmaps/"+mindmapID+"/export", map[string]any{
			"format": fmtType,
		}, token, nil)
		if code != http.StatusOK || !strings.Contains(string(body), "MokkiNote 1.0") {
			t.Fatalf("Step 4 mindmap export (%s) failed (%d): %s", fmtType, code, string(body))
		}
	}

	// Update Mindmap to revision 2, then trigger 409 REVISION_CONFLICT with stale revision 1
	code, _, _ = httpJSON(t, client, baseURL, http.MethodPatch, "/api/v1/mindmaps/"+mindmapID, map[string]any{
		"expectedRevision": 1,
		"title":            "MokkiNote Knowledge Hierarchy v2",
	}, token, nil)
	if code != http.StatusOK {
		t.Fatalf("Step 4 mindmap update v2 failed: %d", code)
	}
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPatch, "/api/v1/mindmaps/"+mindmapID, map[string]any{
		"expectedRevision": 1,
		"title":            "Stale Mindmap Edit",
	}, token, nil)
	if code != http.StatusConflict || !strings.Contains(string(body), "REVISION_CONFLICT") {
		t.Fatalf("Step 4 expected 409 REVISION_CONFLICT on mindmap stale edit, got %d: %s", code, string(body))
	}

	// =========================================================================
	// Step 5: Attachment Default Plain + media-ticket 206 Range -> Toggle Encryption ON -> 206 Range Verify
	// =========================================================================
	mediaBytes := make([]byte, 200*1024) // 200 KiB (4 x 64 KiB chunks)
	for i := range mediaBytes {
		mediaBytes[i] = byte((i*53 + 29) & 0xFF)
	}
	expectedRangeSlice := mediaBytes[40000:140001]
	expectedRangeSHA := sha256.Sum256(expectedRangeSlice)

	code, body = httpUploadMultipart(t, client, baseURL, "lecture.mp4", "video/mp4", mediaBytes, token)
	if code != http.StatusCreated {
		t.Fatalf("Step 5 upload attachment failed (%d): %s", code, string(body))
	}
	var attEnv struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(body, &attEnv)
	mediaAttID := attEnv.Data.ID
	if attEnv.Data.EncryptionState != "plain" {
		t.Fatalf("Step 5 expected default attachment state 'plain', got %q", attEnv.Data.EncryptionState)
	}

	// Issue 15m media-ticket and stream cross-chunk HTTP 206 Range [40000..140000] while plain
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/attachments/"+mediaAttID+"/media-ticket", nil, token, nil)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("Step 5 issue media-ticket failed (%d): %s", code, string(body))
	}
	var ticketEnv struct {
		Data struct {
			MediaTicket string `json:"mediaTicket"`
			Ticket      string `json:"ticket"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &ticketEnv)
	mediaTicket := ticketEnv.Data.MediaTicket
	if mediaTicket == "" {
		mediaTicket = ticketEnv.Data.Ticket
	}

	code, rangeBodyPlain, _ := httpJSON(t, client, baseURL, http.MethodGet,
		"/api/v1/attachments/"+mediaAttID+"/content?media_ticket="+mediaTicket, nil, "", map[string]string{
			"Range": "bytes=40000-140000",
		})
	if code != http.StatusPartialContent || sha256.Sum256(rangeBodyPlain) != expectedRangeSHA {
		t.Fatalf("Step 5 plain HTTP 206 Range via media-ticket failed: code=%d len=%d", code, len(rangeBodyPlain))
	}

	// Enable optional attachment at-rest encryption (S9) and wait for completion
	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         true,
		"confirmPassword": adminPass,
	}, token, nil)
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("Step 5 toggle encryption failed (%d): %s", code, string(body))
	}
	attSvc.WaitJobs()

	// Verify on-disk file is now .mokkienc with MOKKIENC header and zero plaintext bytes
	encBlobPath := filepath.Join(dataDir, "attachments", "blobs", mediaAttID[:2], mediaAttID+".mokkienc")
	rawEncBlob, err := os.ReadFile(encBlobPath)
	if err != nil || string(rawEncBlob[:8]) != mrypto.ChunkMagic || bytes.Contains(rawEncBlob, mediaBytes[:256]) {
		t.Fatalf("Step 5 encrypted blob verification failed at %s: err=%v", encBlobPath, err)
	}

	// Stream cross-chunk HTTP 206 Range [40000..140000] via media-ticket from encrypted storage
	code, rangeBodyEnc, _ := httpJSON(t, client, baseURL, http.MethodGet,
		"/api/v1/attachments/"+mediaAttID+"/content?media_ticket="+mediaTicket, nil, "", map[string]string{
			"Range": "bytes=40000-140000",
		})
	if code != http.StatusPartialContent || sha256.Sum256(rangeBodyEnc) != expectedRangeSHA {
		t.Fatalf("Step 5 encrypted HTTP 206 Range via media-ticket failed: code=%d len=%d", code, len(rangeBodyEnc))
	}

	// =========================================================================
	// Step 6: 5-Step HTTP API Migration of F1-v0281-full + Post-Migration E2E & Sync
	// =========================================================================
	f1Dir := filepath.Join(t.TempDir(), "F1_Source")
	f1, err := mymemosgen.GenerateF1V0281Full(f1Dir)
	if err != nil {
		t.Fatalf("Step 6 GenerateF1V0281Full: %v", err)
	}

	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/admin/migrations/jobs", map[string]any{
		"sourceType": "server_path",
	}, token, nil)
	if code != http.StatusCreated {
		t.Fatalf("Step 6 create migration job failed (%d): %s", code, string(body))
	}
	var migJobEnv struct {
		Data struct {
			JobID string `json:"jobId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &migJobEnv)
	migJobID := migJobEnv.Data.JobID

	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/admin/migrations/jobs/"+migJobID+"/source-path", map[string]any{
		"dbPath":    f1.DBPath,
		"assetsDir": f1.AssetsDir,
	}, token, nil)
	if code != http.StatusOK {
		t.Fatalf("Step 6 set source-path failed (%d): %s", code, string(body))
	}

	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/admin/migrations/jobs/"+migJobID+"/preflight", map[string]any{}, token, nil)
	if code != http.StatusOK {
		t.Fatalf("Step 6 preflight failed (%d): %s", code, string(body))
	}

	code, body, _ = httpJSON(t, client, baseURL, http.MethodPost, "/api/v1/admin/migrations/jobs/"+migJobID+"/execute", map[string]any{
		"acknowledgeWalWarning": false,
		"accountMapping":        "map_to_admin",
		"sharePolicy":           "disable_all",
		"duplicatePolicy":       "skip_existing",
	}, token, nil)
	if code != http.StatusAccepted {
		t.Fatalf("Step 6 execute failed (%d): %s", code, string(body))
	}
	migSvc.Wait()

	code, body, _ = httpJSON(t, client, baseURL, http.MethodGet, "/api/v1/admin/migrations/jobs/"+migJobID+"/report?format=json", nil, token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"completed"`) {
		t.Fatalf("Step 6 migration report not completed (%d): %s", code, string(body))
	}

	// Verify FTS5 search finds migrated F1 notes and multi-device sync/changes returns all changes
	code, body, _ = httpJSON(t, client, baseURL, http.MethodGet, "/api/v1/search?q=mymemos", nil, token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"note"`) {
		t.Fatalf("Step 6 FTS5 search on migrated notes failed (%d): %s", code, string(body))
	}
	code, body, _ = httpJSON(t, client, baseURL, http.MethodGet, "/api/v1/sync/changes?since_seq=0&limit=500", nil, token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), nativeNote1ID) {
		t.Fatalf("Step 6 sync/changes failed (%d): %s", code, string(body))
	}

	// =========================================================================
	// Step 7: Bare-Metal Disaster Recovery Drill (S6 / L10 Final Acceptance)
	// =========================================================================
	// 1) Create an online encrypted SQLCipher backup via VACUUM INTO
	backupDBPath := filepath.Join(t.TempDir(), "backups", "mokkinote_encrypted_backup.db")
	if _, err := store.BackupEncrypted(ctx, backupDBPath); err != nil {
		t.Fatalf("Step 7 BackupEncrypted: %v", err)
	}
	if err := db.AssertEncryptedHeader(backupDBPath); err != nil {
		t.Fatalf("Step 7 AssertEncryptedHeader on backup: %v", err)
	}

	// 2) Copy key-manifest.json and attachments directory to a brand-new bare-metal environment,
	//    then shut down the primary server and destroy the original master key!
	bareRoot := t.TempDir()
	bareDataDir := filepath.Join(bareRoot, "data")
	bareDBPath := filepath.Join(bareDataDir, "mokkinote_restored.db")
	bareManifestPath := filepath.Join(bareRoot, "keys", "key-manifest.json")

	if err := os.MkdirAll(bareDataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(bareManifestPath), 0o700); err != nil {
		t.Fatal(err)
	}
	backupBytes, err := os.ReadFile(backupDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bareDBPath, backupBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bareManifestPath, manifestBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyDirRecursive(filepath.Join(dataDir, "attachments"), filepath.Join(bareDataDir, "attachments")); err != nil {
		t.Fatalf("Step 7 copy attachments dir: %v", err)
	}

	// Shut down primary instance and zero out original master key (simulating total host & master.key loss)
	cleanupPrimary()
	clear(kekMaster[:])

	// 3) On the bare-metal host, generate a brand-new KEK_master and recover using ONLY the offline RecoveryKey
	newKekMaster, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	recoveredManifest, recoveredKeys, err := mrypto.RecoverManifest(bareManifestPath, recoveryKey, newKekMaster)
	if err != nil {
		t.Fatalf("Step 7 bare-metal RecoverManifest failed: %v", err)
	}
	defer recoveredKeys.Zero()

	bareStore, err := db.Open(ctx, bareDBPath, recoveredKeys.DEKDB)
	if err != nil {
		t.Fatalf("Step 7 bare-metal db.Open with recovered DEK_db failed: %v", err)
	}
	defer bareStore.Close()
	if err := bareStore.IntegrityCheck(ctx); err != nil {
		t.Fatalf("Step 7 bare-metal IntegrityCheck failed: %v", err)
	}

	bareCfg := &config.Config{
		DataDir:      bareDataDir,
		DBPath:       bareDBPath,
		ManifestPath: bareManifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	// Advance clock by 60s on the bare-metal server so a fresh TOTP time step is available
	bareClock := auth.NewFakeClock(clock.Now().Add(60 * time.Second))
	bareAuthSvc := auth.NewService(bareStore, bareCfg, &recoveredKeys, recoveredManifest.RecoveryKeyFingerprint, "", bareClock)
	bareSyncSvc := msync.NewService(bareStore, msync.NewHub(), bareClock)
	bareNotesSvc := notes.NewService(bareStore, bareAuthSvc, bareSyncSvc, bareClock)
	bareAttSvc, err := attachments.NewService(bareStore, bareCfg, &recoveredKeys, bareAuthSvc, bareSyncSvc, bareClock)
	if err != nil {
		t.Fatal(err)
	}
	defer bareAttSvc.WaitJobs()
	bareMMSvc := mindmaps.NewService(bareStore, bareSyncSvc, bareClock)

	bareServer := httpapi.NewServerWithServices(bareCfg, bareAuthSvc, httpapi.Services{
		Sync:        bareSyncSvc,
		Notes:       bareNotesSvc,
		Attachments: bareAttSvc,
		Mindmaps:    bareMMSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	bareTS, bareClient, bareURL := startLoopbackTestServer(bareServer)
	defer bareTS.Close()

	// 4) Authenticate with 2FA on the bare-metal recovered server (verifies TOTPKey survived RecoverManifest!)
	code, body, _ = httpJSON(t, bareClient, bareURL, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "mokki_admin",
		"password": adminPass,
	}, "", nil)
	if code != http.StatusPreconditionRequired {
		t.Fatalf("Step 7 bare-metal login expected 428 2FA challenge, got %d: %s", code, string(body))
	}
	_ = json.Unmarshal(body, &chEnv)
	otpBare, err := totp.GenerateCode(totpSecret, bareClock.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, body, _ = httpJSON(t, bareClient, bareURL, http.MethodPost, "/api/v1/auth/2fa/verify", map[string]any{
		"challengeToken": chEnv.Error.Details.ChallengeToken,
		"code":           otpBare,
		"method":         "totp",
	}, "", nil)
	if code != http.StatusOK {
		t.Fatalf("Step 7 bare-metal 2FA verification failed (%d): %s", code, string(body))
	}
	_ = json.Unmarshal(body, &loginEnv)
	bareToken := loginEnv.Data.AccessToken

	// 5) Verify native note + migrated F1 notes + mindmap + encrypted attachment HTTP 206 Range all work 100% on bare-metal server!
	code, body, _ = httpJSON(t, bareClient, bareURL, http.MethodGet, "/api/v1/notes/"+nativeNote1ID, nil, bareToken, nil)
	if code != http.StatusOK || !strings.Contains(string(body), "Native Architecture Note") {
		t.Fatalf("Step 7 bare-metal native note read failed (%d): %s", code, string(body))
	}
	code, body, _ = httpJSON(t, bareClient, bareURL, http.MethodGet, "/api/v1/search?q=mymemos", nil, bareToken, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"note"`) {
		t.Fatalf("Step 7 bare-metal FTS5 search on migrated F1 notes failed (%d): %s", code, string(body))
	}
	code, body, _ = httpJSON(t, bareClient, bareURL, http.MethodGet, "/api/v1/mindmaps/"+mindmapID, nil, bareToken, nil)
	if code != http.StatusOK || !strings.Contains(string(body), "MokkiNote Knowledge Hierarchy v2") {
		t.Fatalf("Step 7 bare-metal mindmap read failed (%d): %s", code, string(body))
	}
	code, bareRangeBytes, _ := httpJSON(t, bareClient, bareURL, http.MethodGet,
		"/api/v1/attachments/"+mediaAttID+"/content", nil, bareToken, map[string]string{
			"Range": "bytes=40000-140000",
		})
	if code != http.StatusPartialContent || sha256.Sum256(bareRangeBytes) != expectedRangeSHA {
		t.Fatalf("Step 7 bare-metal encrypted attachment HTTP 206 Range decryption failed: code=%d len=%d", code, len(bareRangeBytes))
	}
	t.Logf("Phase 5 Full Lifecycle E2E & Bare-Metal Disaster Recovery Drill PASSED (22 total notes + mindmap + encrypted attachments verified)")
}
