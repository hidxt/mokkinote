package v11_niannian

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/niannian"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const qaLiveAISecret = "sk-mokki-qa-live-secret-key-8899"

type v11Harness struct {
	t           *testing.T
	ctx         context.Context
	dataDir     string
	dbPath      string
	store       *db.Store
	keys        mrypto.UnlockedKeys
	attSvc      *attachments.Service
	srv         *httpapi.Server
	admin1Pass  string
	admin1Token string
	admin1PAT   string
	admin2Token string
	aliceID     string
	aliceToken  string
	alicePAT    string
}

func newV11Harness(t *testing.T, allowLoopbackForTest bool) *v11Harness {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	dbPath := filepath.Join(dataDir, "mokkinote.db")
	manifestPath := filepath.Join(tmp, "keys", "key-manifest.json")

	kek, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatalf("GenerateRandomKey32: %v", err)
	}
	manifest, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	cfg := &config.Config{
		DataDir:      dataDir,
		DBPath:       dbPath,
		ManifestPath: manifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	fc := auth.NewFakeClock(time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, manifest.RecoveryKeyFingerprint, recKey, fc)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		t.Fatalf("EnsureBootstrapRow: %v", err)
	}

	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	notesSvc := notes.NewService(store, authSvc, syncSvc, fc)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, fc)
	if err != nil {
		t.Fatalf("attachments.NewService: %v", err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, fc)
	aiSvc := ai.NewService(store, &keys, allowLoopbackForTest)
	nnSvc := niannian.NewService(store, aiSvc, attSvc, notesSvc, syncSvc.Hub(), fc.Now)

	srv := httpapi.NewServerWithServices(cfg, authSvc, httpapi.Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
		AI:          aiSvc,
		Niannian:    nnSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	t.Cleanup(func() {
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	})

	h := &v11Harness{
		t:          t,
		ctx:        ctx,
		dataDir:    dataDir,
		dbPath:     dbPath,
		store:      store,
		keys:       keys,
		attSvc:     attSvc,
		srv:        srv,
		admin1Pass: "Admin1#Mokki2026!Secure",
	}

	// 1. Bootstrap primary ADMIN (admin1)
	recInit := h.doJSON(http.MethodPost, "/api/v1/bootstrap/init", map[string]any{
		"setupToken":       setupToken,
		"username":         "admin1",
		"password":         h.admin1Pass,
		"instanceTimezone": "Asia/Shanghai",
	}, "", nil)
	if recInit.Code != http.StatusCreated {
		t.Fatalf("bootstrap init failed (%d): %s", recInit.Code, recInit.Body.String())
	}
	var initEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recInit.Body.Bytes(), &initEnv)
	h.admin1Token = initEnv.Data.AccessToken

	// Create PAT for admin1 with wildcard scope
	recAdminPAT := h.doJSON(http.MethodPost, "/api/v1/auth/tokens", map[string]any{
		"name":   "admin1-full-pat",
		"scopes": []string{"*"},
	}, h.admin1Token, nil)
	if recAdminPAT.Code != http.StatusCreated {
		t.Fatalf("create admin1 PAT failed (%d): %s", recAdminPAT.Code, recAdminPAT.Body.String())
	}
	var patEnv struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAdminPAT.Body.Bytes(), &patEnv)
	h.admin1PAT = patEnv.Data.Token

	// 2. Create a SECOND ADMIN (admin2) to verify strict per-user privacy even against other admins
	recAdmin2 := h.doJSON(http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "admin2",
		"password": "Admin2#Mokki2026!Secure",
		"role":     "ADMIN",
	}, h.admin1Token, nil)
	if recAdmin2.Code != http.StatusCreated {
		t.Fatalf("create admin2 failed (%d): %s", recAdmin2.Code, recAdmin2.Body.String())
	}
	recAdmin2Login := h.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":   "admin2",
		"password":   "Admin2#Mokki2026!Secure",
		"clientType": "cli",
	}, "", nil)
	if recAdmin2Login.Code != http.StatusOK {
		t.Fatalf("admin2 login failed (%d): %s", recAdmin2Login.Code, recAdmin2Login.Body.String())
	}
	var admin2LoginEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAdmin2Login.Body.Bytes(), &admin2LoginEnv)
	h.admin2Token = admin2LoginEnv.Data.AccessToken

	// 3. Create standard USER (alice) + PAT
	recAlice := h.doJSON(http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "alice",
		"password": "Alice#Mokki2026!Secure",
		"role":     "USER",
	}, h.admin1Token, nil)
	if recAlice.Code != http.StatusCreated {
		t.Fatalf("create alice failed (%d): %s", recAlice.Code, recAlice.Body.String())
	}
	var aliceUserEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAlice.Body.Bytes(), &aliceUserEnv)
	h.aliceID = aliceUserEnv.Data.ID

	recAliceLogin := h.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":   "alice",
		"password":   "Alice#Mokki2026!Secure",
		"clientType": "cli",
	}, "", nil)
	if recAliceLogin.Code != http.StatusOK {
		t.Fatalf("alice login failed (%d): %s", recAliceLogin.Code, recAliceLogin.Body.String())
	}
	var aliceLoginEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAliceLogin.Body.Bytes(), &aliceLoginEnv)
	h.aliceToken = aliceLoginEnv.Data.AccessToken

	recAlicePAT := h.doJSON(http.MethodPost, "/api/v1/auth/tokens", map[string]any{
		"name":   "alice-pat",
		"scopes": []string{"*"},
	}, h.aliceToken, nil)
	if recAlicePAT.Code != http.StatusCreated {
		t.Fatalf("create alice PAT failed (%d): %s", recAlicePAT.Code, recAlicePAT.Body.String())
	}
	var alicePatEnv struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAlicePAT.Body.Bytes(), &alicePatEnv)
	h.alicePAT = alicePatEnv.Data.Token

	return h
}

func (h *v11Harness) doJSON(method, path string, body any, bearer string, extraHeaders map[string]string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal JSON body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	req.RemoteAddr = "127.0.0.1:51234"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

func (h *v11Harness) doMultipart(path, bearer, fieldName, filename, contentType string, payload []byte, extraFields map[string]string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		_ = mw.WriteField(k, v)
	}
	partHdr := make(textproto.MIMEHeader)
	partHdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, filename))
	partHdr.Set("Content-Type", contentType)
	part, err := mw.CreatePart(partHdr)
	if err != nil {
		h.t.Fatalf("CreatePart: %v", err)
	}
	if _, err := part.Write(payload); err != nil {
		h.t.Fatalf("write multipart payload: %v", err)
	}
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.RemoteAddr = "127.0.0.1:51234"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

// buildMultiChunkPNG generates a deterministic, non-compressible valid PNG (> 192 KiB, 4+ x 64 KiB AEAD chunks).
func buildMultiChunkPNG(t *testing.T, seed byte, dim int) ([]byte, [32]byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	state := uint64(0x9e3779b97f4a7c15) ^ uint64(seed)
	for y := 0; y < dim; y++ {
		for x := 0; x < dim; x++ {
			// SplitMix64 stream so DEFLATE cannot compress below multi-chunk size.
			state += 0x9e3779b97f4a7c15
			z := state
			z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
			z = (z ^ (z >> 27)) * 0x94d049bb133111eb
			z = z ^ (z >> 31)
			img.SetNRGBA(x, y, color.NRGBA{
				R: byte(z),
				G: byte(z >> 8),
				B: byte(z >> 16),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	raw := buf.Bytes()
	if len(raw) <= 2*65536 {
		t.Fatalf("expected multi-chunk PNG (> 128 KiB), got %d bytes", len(raw))
	}
	return raw, sha256.Sum256(raw)
}

// 1. RBAC & PAT Rejection on all /api/v1/admin/ai/providers* endpoints
func TestV11_RBAC_And_PAT_Isolation_On_AdminAIProviders(t *testing.T) {
	h := newV11Harness(t, false)

	// Admin JWT creates a valid public-HTTPS provider so {providerId} routes have a real target
	recCreate := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name":         "ProdOpenAI",
		"providerType": "openai_compatible",
		"baseUrl":      "https://api.openai.com/v1",
		"apiKey":       qaLiveAISecret,
		"chatModel":    "gpt-4o-mini",
	}, h.admin1Token, nil)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("admin1 JWT create provider failed (%d): %s", recCreate.Code, recCreate.Body.String())
	}
	var provEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &provEnv)
	providerID := provEnv.Data.ID

	endpoints := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/admin/ai/providers", nil},
		{http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
			"name": "P2", "providerType": "openai_compatible", "baseUrl": "https://api.openai.com/v1", "apiKey": qaLiveAISecret,
		}},
		{http.MethodPatch, "/api/v1/admin/ai/providers/" + providerID, map[string]any{"name": "Tampered"}},
		{http.MethodPost, "/api/v1/admin/ai/providers/" + providerID + "/test", map[string]any{}},
		{http.MethodDelete, "/api/v1/admin/ai/providers/" + providerID, nil},
	}

	for _, ep := range endpoints {
		// Unauthenticated -> 401
		recUnauth := h.doJSON(ep.method, ep.path, ep.body, "", nil)
		if recUnauth.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated %s %s, got %d", ep.method, ep.path, recUnauth.Code)
		}

		// Standard USER JWT -> 403 FORBIDDEN
		recUserJWT := h.doJSON(ep.method, ep.path, ep.body, h.aliceToken, nil)
		if recUserJWT.Code != http.StatusForbidden || !strings.Contains(recUserJWT.Body.String(), `"FORBIDDEN"`) {
			t.Fatalf("expected 403 FORBIDDEN for USER JWT on %s %s, got %d: %s", ep.method, ep.path, recUserJWT.Code, recUserJWT.Body.String())
		}

		// Standard USER PAT -> 403 FORBIDDEN
		recUserPAT := h.doJSON(ep.method, ep.path, ep.body, h.alicePAT, nil)
		if recUserPAT.Code != http.StatusForbidden || !strings.Contains(recUserPAT.Body.String(), `"FORBIDDEN"`) {
			t.Fatalf("expected 403 FORBIDDEN for USER PAT on %s %s, got %d: %s", ep.method, ep.path, recUserPAT.Code, recUserPAT.Body.String())
		}

		// ADMIN PAT (even with scopes=["*"]) -> 403 FORBIDDEN (RequireJWTOnly)
		recAdminPAT := h.doJSON(ep.method, ep.path, ep.body, h.admin1PAT, nil)
		if recAdminPAT.Code != http.StatusForbidden || !strings.Contains(recAdminPAT.Body.String(), `"FORBIDDEN"`) {
			t.Fatalf("expected 403 FORBIDDEN for ADMIN PAT on %s %s, got %d: %s", ep.method, ep.path, recAdminPAT.Code, recAdminPAT.Body.String())
		}
	}
}

// 2. Production SSRF netguard (allowLoopbackForTest=false): blocks loopback, link-local metadata, RFC1918, IPv6 loopback with zero outbound hits
func TestV11_Production_SSRF_Netguard_ZeroOutbound(t *testing.T) {
	h := newV11Harness(t, false) // Production mode: allowLoopbackForTest = false

	var canaryHits atomic.Int32
	canary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		canaryHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer canary.Close()

	blockedTargets := []string{
		"http://127.0.0.1:8080",
		"https://169.254.169.254",
		"https://10.0.0.1",
		"https://[::1]",
		canary.URL,
		"http://localhost:11434/v1",
		"http://api.openai.com/v1", // plaintext HTTP to public host must also be blocked
	}

	// 2A. Blocked on POST /api/v1/admin/ai/providers
	for _, target := range blockedTargets {
		rec := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
			"name":         "SSRFProbe",
			"providerType": "openai_compatible",
			"baseUrl":      target,
			"apiKey":       qaLiveAISecret,
			"chatModel":    "gpt-4o-mini",
		}, h.admin1Token, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"SSRF_BLOCKED"`) {
			t.Fatalf("expected 400 SSRF_BLOCKED creating provider with %q, got %d: %s", target, rec.Code, rec.Body.String())
		}
	}

	// 2B. Create a valid HTTPS provider, then test both PATCH rejection and transport-level /test defense-in-depth
	recValid := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name":         "SafeInitial",
		"providerType": "openai_compatible",
		"baseUrl":      "https://api.openai.com/v1",
		"apiKey":       qaLiveAISecret,
		"chatModel":    "gpt-4o-mini",
	}, h.admin1Token, nil)
	if recValid.Code != http.StatusCreated {
		t.Fatalf("create valid provider failed (%d): %s", recValid.Code, recValid.Body.String())
	}
	var validEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recValid.Body.Bytes(), &validEnv)
	provID := validEnv.Data.ID

	for _, target := range blockedTargets {
		// PATCH must block with 400 SSRF_BLOCKED
		recPatch := h.doJSON(http.MethodPatch, "/api/v1/admin/ai/providers/"+provID, map[string]any{
			"baseUrl": target,
		}, h.admin1Token, nil)
		if recPatch.Code != http.StatusBadRequest || !strings.Contains(recPatch.Body.String(), `"SSRF_BLOCKED"`) {
			t.Fatalf("expected 400 SSRF_BLOCKED patching provider to %q, got %d: %s", target, recPatch.Code, recPatch.Body.String())
		}

		// Mutate DB row directly to simulate tampered DB state and verify /test transport netguard STILL blocks with 0 outbound packets
		err := h.store.WithWriteTx(h.ctx, func(ctx context.Context, conn *sql.Conn) error {
			_, execErr := conn.ExecContext(ctx, `UPDATE ai_providers SET base_url = ? WHERE id = ?`, target, provID)
			return execErr
		})
		if err != nil {
			t.Fatalf("direct SQL update for defense-in-depth test: %v", err)
		}

		recTest := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers/"+provID+"/test", map[string]any{}, h.admin1Token, nil)
		if recTest.Code != http.StatusBadRequest || !strings.Contains(recTest.Body.String(), `"SSRF_BLOCKED"`) {
			t.Fatalf("expected 400 SSRF_BLOCKED on /test for %q, got %d: %s", target, recTest.Code, recTest.Body.String())
		}
	}

	if hits := canaryHits.Load(); hits != 0 {
		t.Fatalf("SSRF netguard leaked %d outbound requests to local canary!", hits)
	}
}

// 3. AI API Key Encryption at Rest, AAD Tamper Fail-Closed, and Zero Plaintext Leakage
func TestV11_APIKey_Encryption_AAD_Tamper_FailClosed_And_ZeroLeak(t *testing.T) {
	h := newV11Harness(t, true)

	var upstreamHits atomic.Int32
	var echoSecretInStream atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+qaLiveAISecret {
			http.Error(w, "invalid bearer", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-4o-mini"}]}`)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			if echoSecretInStream.Load() {
				// Split raw secret across two SSE deltas to verify cross-chunk streamRedactor!
				half := len(qaLiveAISecret) / 2
				c1, _ := json.Marshal("Echoing key: " + qaLiveAISecret[:half])
				c2, _ := json.Marshal(qaLiveAISecret[half:] + " end.")
				_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", string(c1))
				fl.Flush()
				_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", string(c2))
				fl.Flush()
			} else {
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Safe reply.\"}}]}\n\n")
				fl.Flush()
			}
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			fl.Flush()
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	recCreate := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name":         "EncryptedVaultAI",
		"providerType": "openai_compatible",
		"baseUrl":      upstream.URL + "/v1",
		"apiKey":       qaLiveAISecret,
		"chatModel":    "gpt-4o-mini",
		"enabled":      true,
		"isDefault":    true,
	}, h.admin1Token, nil)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create provider failed (%d): %s", recCreate.Code, recCreate.Body.String())
	}
	if strings.Contains(recCreate.Body.String(), qaLiveAISecret) {
		t.Fatal("SECURITY LEAK: plaintext API key returned in POST /admin/ai/providers")
	}
	var provEnv struct {
		Data struct {
			ID         string `json:"id"`
			APIKeyHint string `json:"apiKeyHint"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &provEnv)
	provID := provEnv.Data.ID
	if provEnv.Data.APIKeyHint != "sk-...8899" {
		t.Fatalf("expected apiKeyHint sk-...8899, got %q", provEnv.Data.APIKeyHint)
	}

	// Verify GET & PATCH never expose plaintext key
	recList := h.doJSON(http.MethodGet, "/api/v1/admin/ai/providers", nil, h.admin1Token, nil)
	if recList.Code != http.StatusOK || strings.Contains(recList.Body.String(), qaLiveAISecret) {
		t.Fatalf("GET /admin/ai/providers leaked key or failed (%d): %s", recList.Code, recList.Body.String())
	}
	recPatch := h.doJSON(http.MethodPatch, "/api/v1/admin/ai/providers/"+provID, map[string]any{"name": "EncryptedVaultAI-v2"}, h.admin1Token, nil)
	if recPatch.Code != http.StatusOK || strings.Contains(recPatch.Body.String(), qaLiveAISecret) {
		t.Fatalf("PATCH /admin/ai/providers leaked key or failed (%d): %s", recPatch.Code, recPatch.Body.String())
	}

	// Inspect SQLCipher ai_providers table directly + raw .db file bytes on disk
	var nonce, ciphertext []byte
	var keyVersion int
	var hint string
	if err := h.store.Reader().QueryRowContext(h.ctx,
		`SELECT api_key_nonce, api_key_ciphertext, api_key_version, api_key_hint FROM ai_providers WHERE id = ?`,
		provID).Scan(&nonce, &ciphertext, &keyVersion, &hint); err != nil {
		t.Fatalf("query ai_providers row: %v", err)
	}
	if len(nonce) != 12 || len(ciphertext) < len(qaLiveAISecret)+16 || keyVersion != 1 || hint != "sk-...8899" {
		t.Fatalf("unexpected encrypted column state: nonce=%d cipher=%d ver=%d hint=%q", len(nonce), len(ciphertext), keyVersion, hint)
	}
	if bytes.Contains(ciphertext, []byte(qaLiveAISecret)) || bytes.Contains(ciphertext, []byte("mokki-qa-live")) {
		t.Fatal("SECURITY LEAK: ai_providers.api_key_ciphertext contains plaintext substring!")
	}
	rawDBBytes, err := os.ReadFile(h.dbPath)
	if err != nil {
		t.Fatalf("read raw db file: %v", err)
	}
	if bytes.Contains(rawDBBytes, []byte(qaLiveAISecret)) {
		t.Fatal("SECURITY LEAK: raw SQLCipher .db file contains plaintext API key!")
	}

	// Verify normal connectivity test works before tamper
	recTestOK := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers/"+provID+"/test", map[string]any{}, h.admin1Token, nil)
	if recTestOK.Code != http.StatusOK || !strings.Contains(recTestOK.Body.String(), `"ok":true`) {
		t.Fatalf("expected /test 200 ok before tamper, got %d: %s", recTestOK.Code, recTestOK.Body.String())
	}

	// Verify cross-chunk SSE streamRedactor strips accidental upstream key echo
	echoSecretInStream.Store(true)
	recMom := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{"title": "Redaction Check", "triggerPhotoGreeting": false}, h.aliceToken, nil)
	var momEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recMom.Body.Bytes(), &momEnv)
	recStream := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momEnv.Data.ID+"/chat", map[string]any{
		"content": "test redaction",
	}, h.aliceToken, map[string]string{"Accept": "text/event-stream"})
	if recStream.Code != http.StatusOK {
		t.Fatalf("chat stream failed (%d): %s", recStream.Code, recStream.Body.String())
	}
	if strings.Contains(recStream.Body.String(), qaLiveAISecret) || !strings.Contains(recStream.Body.String(), "[redacted]") {
		t.Fatalf("expected streamRedactor to replace split secret with [redacted], got:\n%s", recStream.Body.String())
	}
	echoSecretInStream.Store(false)

	// Tamper api_key_version in SQLCipher (1 -> 2) without re-encrypting ciphertext -> AAD mismatch MUST Fail-Closed!
	if err := h.store.WithWriteTx(h.ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, execErr := conn.ExecContext(ctx, `UPDATE ai_providers SET api_key_version = 2 WHERE id = ?`, provID)
		return execErr
	}); err != nil {
		t.Fatalf("tamper api_key_version: %v", err)
	}

	upstreamHits.Store(0)
	recTestTampered := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers/"+provID+"/test", map[string]any{}, h.admin1Token, nil)
	if recTestTampered.Code != http.StatusBadGateway || !strings.Contains(recTestTampered.Body.String(), `"AI_UPSTREAM_ERROR"`) {
		t.Fatalf("expected 502 AI_UPSTREAM_ERROR on AAD tamper (/test), got %d: %s", recTestTampered.Code, recTestTampered.Body.String())
	}
	recChatTampered := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momEnv.Data.ID+"/chat", map[string]any{
		"content": "after tamper",
	}, h.aliceToken, map[string]string{"Accept": "text/event-stream"})
	if recChatTampered.Code != http.StatusBadGateway || !strings.Contains(recChatTampered.Body.String(), `"AI_UPSTREAM_ERROR"`) {
		t.Fatalf("expected 502 AI_UPSTREAM_ERROR on AAD tamper (/chat), got %d: %s", recChatTampered.Code, recChatTampered.Body.String())
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("expected 0 outbound hits when AAD verification fails closed, got %d", hits)
	}
}

// 4. Strict Per-User Privacy Isolation (Even Against Another Admin!) + Cache-Control: private, no-store
func TestV11_Strict_PerUser_Privacy_Against_Other_Admins_And_CacheControl(t *testing.T) {
	h := newV11Harness(t, true)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		if strings.Contains(string(body), "Extract at most five durable personal facts") {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"[{\\\"content\\\":\\\"养了一只叫团子的橘猫\\\",\\\"quote\\\":\\\"我家橘猫团子\\\"}]\"}}]}\n\n")
		} else {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"团子一定很可爱。\"}}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		fl.Flush()
	}))
	defer upstream.Close()

	// Admin1 configures global AI provider
	recProv := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name": "SharedEngine", "providerType": "openai_compatible", "baseUrl": upstream.URL + "/v1",
		"apiKey": qaLiveAISecret, "chatModel": "gpt-4o-mini", "visionModel": "gpt-4o", "enabled": true, "isDefault": true,
	}, h.admin1Token, nil)
	if recProv.Code != http.StatusCreated || recProv.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("create provider status=%d cc=%q", recProv.Code, recProv.Header().Get("Cache-Control"))
	}

	// Alice customizes her Niannian settings, uploads a private photo, creates a moment, chats, and creates a manual memory
	recAliceSet := h.doJSON(http.MethodPatch, "/api/v1/niannian/settings", map[string]any{
		"companionName": "阿狸专属小念",
		"personaPrompt": "只属于阿狸的秘密树洞",
	}, h.aliceToken, nil)
	if recAliceSet.Code != http.StatusOK || recAliceSet.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("alice patch settings status=%d cc=%q", recAliceSet.Code, recAliceSet.Header().Get("Cache-Control"))
	}

	pngBytes, _ := buildMultiChunkPNG(t, 11, 240)
	recPhoto := h.doMultipart("/api/v1/attachments", h.aliceToken, "file", "alice_cat.png", "image/png", pngBytes, nil)
	if recPhoto.Code != http.StatusCreated {
		t.Fatalf("alice photo upload failed (%d): %s", recPhoto.Code, recPhoto.Body.String())
	}
	var photoEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recPhoto.Body.Bytes(), &photoEnv)
	alicePhotoID := photoEnv.Data.ID

	recAliceMom := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{
		"attachmentId":         alicePhotoID,
		"title":                "阿狸与团子的秘密午后",
		"momentDate":           "2026-11-24",
		"triggerPhotoGreeting": true,
	}, h.aliceToken, nil)
	if recAliceMom.Code != http.StatusCreated || recAliceMom.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("alice create moment status=%d cc=%q: %s", recAliceMom.Code, recAliceMom.Header().Get("Cache-Control"), recAliceMom.Body.String())
	}
	var aliceMomEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAliceMom.Body.Bytes(), &aliceMomEnv)
	aliceMomentID := aliceMomEnv.Data.ID

	recAliceChat := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+aliceMomentID+"/chat", map[string]any{
		"content": "我家橘猫团子今天在窗台晒太阳",
	}, h.aliceToken, map[string]string{"Accept": "text/event-stream"})
	if recAliceChat.Code != http.StatusOK || recAliceChat.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("alice chat SSE status=%d cc=%q", recAliceChat.Code, recAliceChat.Header().Get("Cache-Control"))
	}

	recAliceMem := h.doJSON(http.MethodPost, "/api/v1/niannian/memories", map[string]any{
		"content":        "阿狸的生日在深秋",
		"sourceMomentId": aliceMomentID,
		"sourceQuote":    "晒太阳",
	}, h.aliceToken, nil)
	if recAliceMem.Code != http.StatusCreated || recAliceMem.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("alice create memory status=%d cc=%q", recAliceMem.Code, recAliceMem.Header().Get("Cache-Control"))
	}
	var aliceMemEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAliceMem.Body.Bytes(), &aliceMemEnv)
	aliceManualMemID := aliceMemEnv.Data.ID

	// Verify BOTH admin1 (instance creator ADMIN) and admin2 (second ADMIN) are strictly isolated from Alice's Niannian data!
	for _, actor := range []struct {
		name  string
		token string
	}{
		{"admin1", h.admin1Token},
		{"admin2", h.admin2Token},
	} {
		// Settings are user-scoped, never leaking Alice's companionName
		recSet := h.doJSON(http.MethodGet, "/api/v1/niannian/settings", nil, actor.token, nil)
		if recSet.Code != http.StatusOK || strings.Contains(recSet.Body.String(), "阿狸") || recSet.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s GET /niannian/settings leaked or missing Cache-Control: %d %q %s", actor.name, recSet.Code, recSet.Header().Get("Cache-Control"), recSet.Body.String())
		}

		// List moments & memories return empty for admin1/admin2
		recListM := h.doJSON(http.MethodGet, "/api/v1/niannian/moments", nil, actor.token, nil)
		if recListM.Code != http.StatusOK || strings.Contains(recListM.Body.String(), aliceMomentID) || recListM.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s GET /niannian/moments leaked Alice's moment: %s", actor.name, recListM.Body.String())
		}
		recListMem := h.doJSON(http.MethodGet, "/api/v1/niannian/memories", nil, actor.token, nil)
		if recListMem.Code != http.StatusOK || strings.Contains(recListMem.Body.String(), "团子") || strings.Contains(recListMem.Body.String(), "阿狸") || recListMem.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s GET /niannian/memories leaked Alice's memories: %s", actor.name, recListMem.Body.String())
		}

		// Direct access by ID to Alice's moment/messages/diary/memories/photo MUST be blocked with 404
		forbiddenOps := []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodGet, "/api/v1/niannian/moments/" + aliceMomentID, nil},
			{http.MethodPatch, "/api/v1/niannian/moments/" + aliceMomentID, map[string]any{"expectedRevision": 1, "title": "AdminPeek"}},
			{http.MethodPost, "/api/v1/niannian/moments/" + aliceMomentID + "/chat", map[string]any{"content": "AdminInject"}},
			{http.MethodPost, "/api/v1/niannian/moments/" + aliceMomentID + "/diary:generate", map[string]any{"stream": false}},
			{http.MethodPost, "/api/v1/niannian/moments/" + aliceMomentID + "/diary:save-note", map[string]any{}},
			{http.MethodDelete, "/api/v1/niannian/moments/" + aliceMomentID, nil},
			{http.MethodDelete, "/api/v1/niannian/moments/" + aliceMomentID + "?permanent=true", nil},
			{http.MethodDelete, "/api/v1/niannian/memories/" + aliceManualMemID, nil},
			// Cross-user foreign key spoofing checks:
			{http.MethodPost, "/api/v1/niannian/moments", map[string]any{"attachmentId": alicePhotoID, "title": "StealPhoto"}},
			{http.MethodPost, "/api/v1/niannian/memories", map[string]any{"content": "SpoofSource", "sourceMomentId": aliceMomentID}},
		}
		for _, op := range forbiddenOps {
			rec := h.doJSON(op.method, op.path, op.body, actor.token, nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("PRIVACY BREACH: %s (%s %s) expected 404, got %d: %s", actor.name, op.method, op.path, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("expected Cache-Control: private, no-store on %s %s error response, got %q", op.method, op.path, rec.Header().Get("Cache-Control"))
			}
		}
	}
}

// 5. Photo Upload + Multimodal Photo Greeting with BOTH Default Plaintext Attachments AND S9 Chunked-AEAD Encrypted Attachments
func TestV11_PhotoGreeting_Plaintext_And_S9_ChunkedAEAD_Encrypted_Attachments(t *testing.T) {
	h := newV11Harness(t, true)

	var mu sync.Mutex
	var receivedImageSHAs [][32]byte
	var receivedModels []string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		rawBody, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(rawBody, &payload)

		for _, m := range payload.Messages {
			var parts []struct {
				Type     string `json:"type"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if json.Unmarshal(m.Content, &parts) == nil {
				for _, p := range parts {
					if p.Type == "image_url" && strings.HasPrefix(p.ImageURL.URL, "data:image/png;base64,") {
						b64 := strings.TrimPrefix(p.ImageURL.URL, "data:image/png;base64,")
						decoded, err := base64.StdEncoding.DecodeString(b64)
						if err == nil {
							mu.Lock()
							receivedImageSHAs = append(receivedImageSHAs, sha256.Sum256(decoded))
							receivedModels = append(receivedModels, payload.Model)
							mu.Unlock()
						}
					}
				}
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		if strings.Contains(string(rawBody), "Write a natural first-person diary") {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"# 加密相册里的星光\\n\\n夜色与灯光交织成温柔的颗粒。\"}}]}\n\n")
		} else {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"我看到了照片里温暖的色彩，这是在哪里拍的呀？\"}}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		fl.Flush()
	}))
	defer upstream.Close()

	recProv := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name": "VisionMock", "providerType": "openai_compatible", "baseUrl": upstream.URL + "/v1",
		"apiKey": qaLiveAISecret, "chatModel": "gpt-4o-mini", "visionModel": "gpt-4o-vision", "enabled": true, "isDefault": true,
	}, h.admin1Token, nil)
	if recProv.Code != http.StatusCreated {
		t.Fatalf("create vision provider failed (%d): %s", recProv.Code, recProv.Body.String())
	}

	// Step 5A: Default Plaintext Attachment (> 128 KiB, 3+ chunks even after EXIF-strip re-encode) -> Photo Greeting
	plainPNG, _ := buildMultiChunkPNG(t, 0xA1, 240)
	recAtt1 := h.doMultipart("/api/v1/attachments", h.aliceToken, "file", "plain_stardust.png", "image/png", plainPNG, nil)
	if recAtt1.Code != http.StatusCreated {
		t.Fatalf("upload plain PNG failed (%d): %s", recAtt1.Code, recAtt1.Body.String())
	}
	var att1Env struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recAtt1.Body.Bytes(), &att1Env)
	if att1Env.Data.EncryptionState != "plain" || att1Env.Data.PlainSizeBytes <= 2*65536 {
		t.Fatalf("expected initial encryptionState='plain' & multi-chunk size, got state=%q size=%d", att1Env.Data.EncryptionState, att1Env.Data.PlainSizeBytes)
	}

	recMom1 := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{
		"attachmentId":         att1Env.Data.ID,
		"title":                "明文星尘时刻",
		"momentDate":           "2026-11-24",
		"triggerPhotoGreeting": true,
	}, h.aliceToken, nil)
	if recMom1.Code != http.StatusCreated {
		t.Fatalf("create moment 1 failed (%d): %s", recMom1.Code, recMom1.Body.String())
	}
	var mom1Env struct {
		Data niannian.Moment `json:"data"`
	}
	_ = json.Unmarshal(recMom1.Body.Bytes(), &mom1Env)
	if len(mom1Env.Data.Messages) != 1 || mom1Env.Data.Messages[0].InputMode != "photo_greeting" || mom1Env.Data.Messages[0].Role != "assistant" {
		t.Fatalf("expected 1 assistant photo_greeting on plain attachment, got %+v", mom1Env.Data.Messages)
	}

	// Step 5B: Toggle S9 Attachment At-Rest Encryption ON (converts att1 to .mokkienc + encrypts new uploads)
	recToggle := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         true,
		"confirmPassword": h.admin1Pass,
	}, h.admin1Token, nil)
	if recToggle.Code != http.StatusAccepted && recToggle.Code != http.StatusOK {
		t.Fatalf("toggle S9 encryption ON failed (%d): %s", recToggle.Code, recToggle.Body.String())
	}
	h.attSvc.WaitJobs()

	// Verify att1 is now encrypted on disk with MOKKIENC magic header
	var storageRelPath, encState string
	if err := h.store.Reader().QueryRowContext(h.ctx,
		`SELECT storage_path, encryption_state FROM attachments WHERE id = ?`, att1Env.Data.ID).Scan(&storageRelPath, &encState); err != nil {
		t.Fatalf("query att1 encryption state: %v", err)
	}
	if encState != "encrypted" || !strings.HasSuffix(storageRelPath, ".mokkienc") {
		t.Fatalf("expected att1 converted to encrypted .mokkienc, got state=%q path=%q", encState, storageRelPath)
	}
	diskBlob1, err := os.ReadFile(filepath.Join(h.dataDir, "attachments", "blobs", filepath.FromSlash(storageRelPath)))
	if err != nil || !bytes.HasPrefix(diskBlob1, []byte("MOKKIENC")) {
		t.Fatalf("expected MOKKIENC magic header on disk for att1 (err=%v)", err)
	}

	// Upload a brand-new multi-chunk PNG (photo2) directly while S9 encryption is active
	encPNG, _ := buildMultiChunkPNG(t, 0xB2, 230)
	recAtt2 := h.doMultipart("/api/v1/attachments", h.aliceToken, "file", "encrypted_nebula.png", "image/png", encPNG, nil)
	if recAtt2.Code != http.StatusCreated {
		t.Fatalf("upload S9 encrypted PNG failed (%d): %s", recAtt2.Code, recAtt2.Body.String())
	}
	var att2Env struct {
		Data attachments.AttachmentDTO `json:"data"`
	}
	_ = json.Unmarshal(recAtt2.Body.Bytes(), &att2Env)
	if att2Env.Data.EncryptionState != "encrypted" || att2Env.Data.PlainSizeBytes <= 2*65536 {
		t.Fatalf("expected new upload encryptionState='encrypted' & multi-chunk size, got state=%q size=%d", att2Env.Data.EncryptionState, att2Env.Data.PlainSizeBytes)
	}

	// Create Moment 2 on the S9 chunked-AEAD encrypted photo -> Niannian must transparently decrypt & greet!
	recMom2 := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{
		"attachmentId":         att2Env.Data.ID,
		"title":                "密文星云时刻",
		"momentDate":           "2026-11-24",
		"triggerPhotoGreeting": true,
	}, h.aliceToken, nil)
	if recMom2.Code != http.StatusCreated {
		t.Fatalf("create moment 2 on S9 encrypted photo failed (%d): %s", recMom2.Code, recMom2.Body.String())
	}
	var mom2Env struct {
		Data niannian.Moment `json:"data"`
	}
	_ = json.Unmarshal(recMom2.Body.Bytes(), &mom2Env)
	if len(mom2Env.Data.Messages) != 1 || mom2Env.Data.Messages[0].InputMode != "photo_greeting" {
		t.Fatalf("expected 1 photo_greeting on S9 encrypted photo, got %+v", mom2Env.Data.Messages)
	}

	// Also generate diary on Moment 1 (whose photo migrated from plain -> .mokkienc) to confirm post-toggle transparent decryption
	recDiary1 := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+mom1Env.Data.ID+"/diary:generate", map[string]any{
		"stream": false,
	}, h.aliceToken, nil)
	if recDiary1.Code != http.StatusOK {
		t.Fatalf("diary:generate on background-encrypted photo failed (%d): %s", recDiary1.Code, recDiary1.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(receivedImageSHAs) != 3 {
		t.Fatalf("expected 3 vision image transmissions (plain greet + encrypted greet + background-encrypted diary), got %d", len(receivedImageSHAs))
	}
	sha0 := hex.EncodeToString(receivedImageSHAs[0][:])
	sha1 := hex.EncodeToString(receivedImageSHAs[1][:])
	sha2 := hex.EncodeToString(receivedImageSHAs[2][:])
	if sha0 != att1Env.Data.PlainSHA256 || sha1 != att2Env.Data.PlainSHA256 || sha2 != att1Env.Data.PlainSHA256 {
		t.Fatalf("vision upstream decoded PNG SHA-256 mismatch! got=%s / %s / %s, want=%s / %s",
			sha0, sha1, sha2, att1Env.Data.PlainSHA256, att2Env.Data.PlainSHA256)
	}
	for i, m := range receivedModels {
		if m != "gpt-4o-vision" {
			t.Fatalf("expected visionModel gpt-4o-vision at call %d, got %q", i, m)
		}
	}
}

// 6, 7, 8. Full Lifecycle: Voice STT Plan A (503 Fallback -> Configured), SSE Chat + Traceable Memories CRUD/Forget,
// Diary Generate + Concurrent Idempotent Save as PRIVATE Note (#念念 + Photo) + Multi-Device Sync
func TestV11_EndToEnd_STT_SSEChat_TraceableMemories_Diary_ConcurrentIdempotentSave_And_Sync(t *testing.T) {
	h := newV11Harness(t, true)

	var mu sync.Mutex
	var lastCompanionSystemPrompt string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			lang := r.FormValue("language")
			model := r.FormValue("model")
			if model != "whisper-large-v3" || lang != "zh" {
				http.Error(w, fmt.Sprintf("unexpected stt params model=%q lang=%q", model, lang), http.StatusBadRequest)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing audio file", http.StatusBadRequest)
				return
			}
			audioData, _ := io.ReadAll(f)
			_ = f.Close()
			if len(audioData) == 0 {
				http.Error(w, "empty audio", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"外婆煮的桂花乌龙茶特别香，我每年秋天都会回江南老家小住。","language":"zh"}`)

		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			bodyStr := string(raw)

			var parsedReq struct {
				Messages []struct {
					Role    string `json:"role"`
					Content any    `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(raw, &parsedReq)

			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			emitChunks := func(chunks ...string) {
				for _, ch := range chunks {
					b, _ := json.Marshal(ch)
					_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", string(b))
					fl.Flush()
				}
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				fl.Flush()
			}

			switch {
			case strings.Contains(bodyStr, "Extract at most five durable personal facts"):
				emitChunks(`[{"content":"每年秋天都会回江南老家小住","quote":"我每年秋天都会回江南老家小住"}]`)
			case strings.Contains(bodyStr, "Write a natural first-person diary"):
				emitChunks("# 桂花乌龙与江南秋意\n\n", "午后捧着外婆煮的桂花乌龙茶，", "熟悉的甜香把记忆拉回了江南老家的院子。")
			case strings.Contains(bodyStr, "请写一句温暖的开场白"):
				emitChunks("院子里的桂花树影真好看，", "这杯茶是谁泡的呀？")
			default:
				if len(parsedReq.Messages) > 0 && parsedReq.Messages[0].Role == "system" {
					if sysStr, ok := parsedReq.Messages[0].Content.(string); ok {
						mu.Lock()
						lastCompanionSystemPrompt = sysStr
						mu.Unlock()
					}
				}
				emitChunks("外婆煮的桂花乌龙茶听着就让人心里暖暖的，", "江南的秋天最适合慢下来小住了。")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	// -------------------------------------------------------------------------
	// Scenario 8: Voice Transcription Plan A (503 STT_NOT_CONFIGURED -> Configured 200 OK)
	// -------------------------------------------------------------------------
	recProvNoSTT := h.doJSON(http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name":         "ChatVisionOnly",
		"providerType": "openai_compatible",
		"baseUrl":      upstream.URL + "/v1",
		"apiKey":       qaLiveAISecret,
		"chatModel":    "gpt-4o-mini",
		"visionModel":  "gpt-4o",
		"sttModel":     "", // STT intentionally omitted!
		"enabled":      true,
		"isDefault":    true,
	}, h.admin1Token, nil)
	if recProvNoSTT.Code != http.StatusCreated {
		t.Fatalf("create provider without STT failed (%d): %s", recProvNoSTT.Code, recProvNoSTT.Body.String())
	}
	var provEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recProvNoSTT.Body.Bytes(), &provEnv)

	recSetBefore := h.doJSON(http.MethodGet, "/api/v1/niannian/settings", nil, h.aliceToken, nil)
	if !strings.Contains(recSetBefore.Body.String(), `"aiConfigured":true`) || !strings.Contains(recSetBefore.Body.String(), `"sttConfigured":false`) {
		t.Fatalf("expected aiConfigured=true & sttConfigured=false, got: %s", recSetBefore.Body.String())
	}

	recSTT503 := h.doMultipart("/api/v1/niannian/transcribe", h.aliceToken, "audio", "clip.webm", "audio/webm", []byte("RIFF-fake-webm-opus"), map[string]string{"language": "zh"})
	if recSTT503.Code != http.StatusServiceUnavailable || !strings.Contains(recSTT503.Body.String(), `"STT_NOT_CONFIGURED"`) {
		t.Fatalf("expected 503 STT_NOT_CONFIGURED for Web Speech API fallback, got %d: %s", recSTT503.Code, recSTT503.Body.String())
	}

	// Enable Whisper STT model on the provider
	recEnableSTT := h.doJSON(http.MethodPatch, "/api/v1/admin/ai/providers/"+provEnv.Data.ID, map[string]any{
		"sttModel": "whisper-large-v3",
	}, h.admin1Token, nil)
	if recEnableSTT.Code != http.StatusOK {
		t.Fatalf("enable sttModel failed (%d): %s", recEnableSTT.Code, recEnableSTT.Body.String())
	}

	recSTTOK := h.doMultipart("/api/v1/niannian/transcribe", h.aliceToken, "audio", "clip.webm", "audio/webm", []byte("RIFF-valid-webm-opus"), map[string]string{"language": "zh"})
	if recSTTOK.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /niannian/transcribe, got %d: %s", recSTTOK.Code, recSTTOK.Body.String())
	}
	var sttEnv struct {
		Data struct {
			Text     string `json:"text"`
			Language string `json:"language"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recSTTOK.Body.Bytes(), &sttEnv)
	if !strings.Contains(sttEnv.Data.Text, "外婆煮的桂花乌龙茶") || sttEnv.Data.Language != "zh" {
		t.Fatalf("unexpected transcription payload: %+v", sttEnv.Data)
	}

	// -------------------------------------------------------------------------
	// Scenario 6: SSE Chat + Traceable Auto-Extracted Memories + Manual + Forget
	// -------------------------------------------------------------------------
	photoBytes, _ := buildMultiChunkPNG(t, 0xC3, 250)
	recPhoto := h.doMultipart("/api/v1/attachments", h.aliceToken, "file", "osmanthus_tea.png", "image/png", photoBytes, nil)
	if recPhoto.Code != http.StatusCreated {
		t.Fatalf("upload osmanthus_tea.png failed (%d)", recPhoto.Code)
	}
	var photoEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recPhoto.Body.Bytes(), &photoEnv)
	photoID := photoEnv.Data.ID

	recMom := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{
		"attachmentId":         photoID,
		"title":                "江南院子桂花茶",
		"momentDate":           "2026-11-24",
		"triggerPhotoGreeting": true,
	}, h.aliceToken, nil)
	if recMom.Code != http.StatusCreated {
		t.Fatalf("create moment failed (%d): %s", recMom.Code, recMom.Body.String())
	}
	var momEnv struct {
		Data niannian.Moment `json:"data"`
	}
	_ = json.Unmarshal(recMom.Body.Bytes(), &momEnv)
	momentID := momEnv.Data.ID

	recChatSSE := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/chat", map[string]any{
		"content":         sttEnv.Data.Text,
		"inputMode":       "voice",
		"clientMessageId": "voice-turn-001",
	}, h.aliceToken, map[string]string{"Accept": "text/event-stream"})
	if recChatSSE.Code != http.StatusOK || !strings.Contains(recChatSSE.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE chat failed (%d): %s", recChatSSE.Code, recChatSSE.Body.String())
	}
	sseRaw := recChatSSE.Body.String()
	for _, want := range []string{"event: delta\n", "event: memory_extracted\n", "每年秋天都会回江南老家小住", "event: done\n"} {
		if !strings.Contains(sseRaw, want) {
			t.Fatalf("SSE stream missing %q in:\n%s", want, sseRaw)
		}
	}

	// Replay identical clientMessageId -> idempotent replay without duplicating memories or messages
	recReplay := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/chat", map[string]any{
		"content":         sttEnv.Data.Text,
		"inputMode":       "voice",
		"clientMessageId": "voice-turn-001",
	}, h.aliceToken, map[string]string{"Accept": "application/json"})
	if recReplay.Code != http.StatusOK {
		t.Fatalf("clientMessageId replay failed (%d): %s", recReplay.Code, recReplay.Body.String())
	}

	// Verify GET /memories traceability fields (sourceMomentId, sourceMomentTitle, sourceQuote)
	recMems := h.doJSON(http.MethodGet, "/api/v1/niannian/memories", nil, h.aliceToken, nil)
	if recMems.Code != http.StatusOK {
		t.Fatalf("GET /memories failed (%d)", recMems.Code)
	}
	var memListEnv struct {
		Data struct {
			Items []niannian.Memory `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recMems.Body.Bytes(), &memListEnv)
	if len(memListEnv.Data.Items) != 1 {
		t.Fatalf("expected 1 deduplicated auto-extracted memory, got %d: %+v", len(memListEnv.Data.Items), memListEnv.Data.Items)
	}
	autoMem := memListEnv.Data.Items[0]
	if autoMem.SourceType != "auto_extracted" || autoMem.SourceMomentID == nil || *autoMem.SourceMomentID != momentID ||
		autoMem.SourceMomentTitle == nil || *autoMem.SourceMomentTitle != "江南院子桂花茶" ||
		autoMem.SourceQuote != "我每年秋天都会回江南老家小住" {
		t.Fatalf("auto-extracted memory traceability mismatch: %+v", autoMem)
	}

	// POST manual memory + verify injection into next chat turn + DELETE ("遗忘") removes it
	recManual := h.doJSON(http.MethodPost, "/api/v1/niannian/memories", map[string]any{
		"content": "对花生过敏，甜点只吃桂花糕",
	}, h.aliceToken, nil)
	if recManual.Code != http.StatusCreated {
		t.Fatalf("POST /memories failed (%d): %s", recManual.Code, recManual.Body.String())
	}
	var manualEnv struct {
		Data niannian.Memory `json:"data"`
	}
	_ = json.Unmarshal(recManual.Body.Bytes(), &manualEnv)
	if manualEnv.Data.SourceType != "user_manual" {
		t.Fatalf("expected sourceType=user_manual, got %q", manualEnv.Data.SourceType)
	}

	// Chat turn 2 verifies both memories are injected into companion context
	recTurn2 := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/chat", map[string]any{
		"content": "今天还配了一碟点心。",
	}, h.aliceToken, map[string]string{"Accept": "application/json"})
	if recTurn2.Code != http.StatusOK {
		t.Fatalf("chat turn 2 failed (%d): %s", recTurn2.Code, recTurn2.Body.String())
	}
	mu.Lock()
	sysPromptBeforeForget := lastCompanionSystemPrompt
	mu.Unlock()
	if !strings.Contains(sysPromptBeforeForget, "对花生过敏") || !strings.Contains(sysPromptBeforeForget, "每年秋天都会回江南老家小住") {
		t.Fatalf("expected active memories injected into companion prompt, got: %s", sysPromptBeforeForget)
	}

	// Forget manual memory via DELETE /api/v1/niannian/memories/{id}
	recForget := h.doJSON(http.MethodDelete, "/api/v1/niannian/memories/"+manualEnv.Data.ID, nil, h.aliceToken, nil)
	if recForget.Code != http.StatusOK {
		t.Fatalf("DELETE /memories/{id} failed (%d): %s", recForget.Code, recForget.Body.String())
	}
	// Deleting again returns 404
	if recForgetAgain := h.doJSON(http.MethodDelete, "/api/v1/niannian/memories/"+manualEnv.Data.ID, nil, h.aliceToken, nil); recForgetAgain.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already-forgotten memory, got %d", recForgetAgain.Code)
	}

	recTurn3 := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/chat", map[string]any{
		"content": "微风吹得人想打盹。",
	}, h.aliceToken, map[string]string{"Accept": "application/json"})
	if recTurn3.Code != http.StatusOK {
		t.Fatalf("chat turn 3 failed (%d)", recTurn3.Code)
	}
	mu.Lock()
	sysPromptAfterForget := lastCompanionSystemPrompt
	mu.Unlock()
	if strings.Contains(sysPromptAfterForget, "对花生过敏") {
		t.Fatalf("FORGET FAILURE: deleted memory still injected into companion prompt: %s", sysPromptAfterForget)
	}

	// -------------------------------------------------------------------------
	// Scenario 7: Diary Generate + Concurrent/Repeated Idempotent Save as PRIVATE Note + Sync
	// -------------------------------------------------------------------------
	recDiary := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:generate", map[string]any{
		"stream":    true,
		"styleHint": "电影感叙事",
	}, h.aliceToken, map[string]string{"Accept": "text/event-stream"})
	if recDiary.Code != http.StatusOK || !strings.Contains(recDiary.Body.String(), "event: delta\n") || !strings.Contains(recDiary.Body.String(), "event: done\n") {
		t.Fatalf("diary:generate SSE failed (%d): %s", recDiary.Code, recDiary.Body.String())
	}

	// Fire 8 concurrent requests with the exact same Idempotency-Key!
	const idemKey = "idemp-niannian-diary-save-race-001"
	const workers = 8
	type saveResp struct {
		code   int
		noteID string
		vis    string
		tags   []string
		atts   []string
		body   string
	}
	results := make([]saveResp, workers)
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			rec := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:save-note", map[string]any{},
				h.aliceToken, map[string]string{"Idempotency-Key": idemKey})
			var env struct {
				Data struct {
					AlreadySaved bool          `json:"alreadySaved"`
					Note         notes.NoteDTO `json:"note"`
				} `json:"data"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &env)
			results[idx] = saveResp{
				code:   rec.Code,
				noteID: env.Data.Note.ID,
				vis:    env.Data.Note.Visibility,
				tags:   env.Data.Note.Tags,
				atts:   env.Data.Note.AttachmentIDs,
				body:   rec.Body.String(),
			}
		}(i)
	}
	close(startGate)
	wg.Wait()

	var canonicalNoteID string
	for i, r := range results {
		if r.code != http.StatusOK || r.noteID == "" {
			t.Fatalf("concurrent diary:save-note worker %d failed (code=%d): %s", i, r.code, r.body)
		}
		if canonicalNoteID == "" {
			canonicalNoteID = r.noteID
		} else if r.noteID != canonicalNoteID {
			t.Fatalf("IDEMPOTENCY VIOLATION: worker %d produced noteID %q != %q", i, r.noteID, canonicalNoteID)
		}
		if r.vis != "private" {
			t.Fatalf("expected PRIVATE note visibility, got %q", r.vis)
		}
		hasNiannianTag := false
		for _, tag := range r.tags {
			if tag == "念念" {
				hasNiannianTag = true
			}
		}
		if !hasNiannianTag || len(r.atts) != 1 || r.atts[0] != photoID {
			t.Fatalf("saved note missing #念念 tag or photo attachment: tags=%v atts=%v", r.tags, r.atts)
		}
	}

	// Sequential retry with the same Idempotency-Key returns alreadySaved=true & identical noteID
	recSaveRetry := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:save-note", map[string]any{},
		h.aliceToken, map[string]string{"Idempotency-Key": idemKey})
	if recSaveRetry.Code != http.StatusOK || !strings.Contains(recSaveRetry.Body.String(), `"alreadySaved":true`) || !strings.Contains(recSaveRetry.Body.String(), canonicalNoteID) {
		t.Fatalf("sequential idempotent save retry failed (%d): %s", recSaveRetry.Code, recSaveRetry.Body.String())
	}

	// Reusing the same Idempotency-Key on a DIFFERENT moment of the same user MUST fail with 409 Conflict
	recOtherMom := h.doJSON(http.MethodPost, "/api/v1/niannian/moments", map[string]any{"title": "Other", "triggerPhotoGreeting": false}, h.aliceToken, nil)
	var otherMomEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recOtherMom.Body.Bytes(), &otherMomEnv)
	recKeyReuse := h.doJSON(http.MethodPost, "/api/v1/niannian/moments/"+otherMomEnv.Data.ID+"/diary:save-note", map[string]any{},
		h.aliceToken, map[string]string{"Idempotency-Key": idemKey})
	if recKeyReuse.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict reusing Idempotency-Key across different moments, got %d: %s", recKeyReuse.Code, recKeyReuse.Body.String())
	}

	// Direct SQL verification: strictly 1 note exists for Alice in `notes`!
	var aliceNoteCount int
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM notes WHERE owner_id = ?`, h.aliceID).Scan(&aliceNoteCount); err != nil {
		t.Fatalf("count alice notes: %v", err)
	}
	if aliceNoteCount != 1 {
		t.Fatalf("expected strictly 1 saved note for Alice after 8 concurrent + 1 sequential saves, got %d", aliceNoteCount)
	}

	// Second device pulls incremental sync changes (`GET /api/v1/sync/changes?since_seq=0`)
	recSync := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=0&limit=100", nil, h.aliceToken, nil)
	if recSync.Code != http.StatusOK {
		t.Fatalf("second device GET /sync/changes failed (%d): %s", recSync.Code, recSync.Body.String())
	}
	var syncEnv struct {
		Data msync.ChangesResponse `json:"data"`
	}
	_ = json.Unmarshal(recSync.Body.Bytes(), &syncEnv)
	foundNoteSync := false
	for _, ch := range syncEnv.Data.Changes {
		if ch.EntityType == "note" && ch.EntityID == canonicalNoteID && strings.EqualFold(ch.Op, "upsert") {
			foundNoteSync = true
			break
		}
	}
	if !foundNoteSync {
		t.Fatalf("second device did not receive sync_change_log upsert for saved diary note %s: %+v", canonicalNoteID, syncEnv.Data.Changes)
	}

	// Second device reads the saved note directly via MokkiNote Notes API
	recGetNote := h.doJSON(http.MethodGet, "/api/v1/notes/"+canonicalNoteID, nil, h.aliceToken, nil)
	if recGetNote.Code != http.StatusOK || !strings.Contains(recGetNote.Body.String(), "桂花乌龙与江南秋意") || !strings.Contains(recGetNote.Body.String(), "osmanthus_tea.png") {
		t.Fatalf("GET /notes/%s missing diary markdown or linked photo: %d %s", canonicalNoteID, recGetNote.Code, recGetNote.Body.String())
	}

	// Final SQLCipher integrity & foreign-key check
	if err := h.store.IntegrityCheck(h.ctx); err != nil {
		t.Fatalf("final store.IntegrityCheck failed: %v", err)
	}
}
