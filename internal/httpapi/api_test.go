package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

func setupTestServer(t *testing.T) (*Server, *bytes.Buffer, string, string, *auth.FakeClock) {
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
	cfg := &config.Config{
		DataDir:      filepath.Join(tmp, "data"),
		DBPath:       dbPath,
		ManifestPath: manifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	fc := auth.NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := NewServer(cfg, authSvc, logger)

	t.Cleanup(func() {
		_ = store.Close()
		keys.Zero()
	})
	return srv, &logBuf, setupToken, recKey, fc
}

func doJSONReq(srv http.Handler, method, path string, body any, headers map[string]string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	var rBody bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&rBody).Encode(body)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, &rBody)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestEndToEndM1AuthCSRFHeadersRedactionAndPreferences(t *testing.T) {
	srv, logBuf, setupToken, recKey, fc := setupTestServer(t)

	// 1. /healthz + security headers + query secret redaction in access logs (B3).
	rec := doJSONReq(srv, "GET", "/healthz?media_ticket=SECRET_TICKET_123&share_token=SECRET_SHARE_456&page=1", nil, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("missing Cache-Control: private, no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing Referrer-Policy: no-referrer, got %q", rec.Header().Get("Referrer-Policy"))
	}
	logStr := logBuf.String()
	if strings.Contains(logStr, "SECRET_TICKET_123") || strings.Contains(logStr, "SECRET_SHARE_456") {
		t.Fatalf("access log leaked sensitive query params: %s", logStr)
	}
	if !strings.Contains(logStr, "media_ticket=[REDACTED]") || !strings.Contains(logStr, "share_token=[REDACTED]") {
		t.Fatalf("access log did not redact query params: %s", logStr)
	}

	// 2. Bootstrap status & init.
	stRec := doJSONReq(srv, "GET", "/api/v1/bootstrap/status", nil, nil, nil)
	if stRec.Code != http.StatusOK {
		t.Fatalf("bootstrap status %d", stRec.Code)
	}
	initRec := doJSONReq(srv, "POST", "/api/v1/bootstrap/init", map[string]any{
		"setupToken":       setupToken,
		"username":         "owner",
		"displayName":      "Owner",
		"password":         "OwnerStrong#2026!",
		"instanceTimezone": "Asia/Shanghai",
	}, nil, nil)
	if initRec.Code != http.StatusCreated {
		t.Fatalf("bootstrap init %d: %s", initRec.Code, initRec.Body.String())
	}
	var initEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
			RecoveryKey string `json:"recoveryKey"`
		} `json:"data"`
	}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initEnv)
	if initEnv.Data.RecoveryKey != recKey {
		t.Fatalf("unexpected recoveryKey returned: %q", initEnv.Data.RecoveryKey)
	}
	cookies := initRec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != RefreshCookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly mokki_refresh cookie, got %+v", cookies)
	}

	// Second bootstrap init MUST return 410 BOOTSTRAP_LOCKED.
	initAgain := doJSONReq(srv, "POST", "/api/v1/bootstrap/init", map[string]any{
		"setupToken":       setupToken,
		"username":         "attacker",
		"password":         "AttackerStrong#2026!",
		"instanceTimezone": "UTC",
	}, nil, nil)
	if initAgain.Code != http.StatusGone {
		t.Fatalf("expected 410 on second bootstrap init, got %d: %s", initAgain.Code, initAgain.Body.String())
	}

	// 3. Acknowledge recovery key.
	ackRec := doJSONReq(srv, "POST", "/api/v1/bootstrap/acknowledge-recovery", map[string]any{
		"recoveryKeyChecksum": recKey,
	}, map[string]string{"Authorization": "Bearer " + initEnv.Data.AccessToken}, nil)
	if ackRec.Code != http.StatusOK {
		t.Fatalf("acknowledge-recovery %d: %s", ackRec.Code, ackRec.Body.String())
	}

	// 4. Refresh CSRF defense: without X-Requested-With -> 403; mismatched Origin -> 403; valid -> 200.
	refNoHdr := doJSONReq(srv, "POST", "/api/v1/auth/refresh", nil, nil, cookies)
	if refNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF without X-Requested-With, got %d", refNoHdr.Code)
	}
	refBadOrigin := doJSONReq(srv, "POST", "/api/v1/auth/refresh", nil, map[string]string{
		"X-Requested-With": "MokkiNote",
		"Origin":           "https://evil.example.com",
	}, cookies)
	if refBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF on mismatched Origin, got %d", refBadOrigin.Code)
	}
	refOK := doJSONReq(srv, "POST", "/api/v1/auth/refresh", nil, map[string]string{
		"X-Requested-With": "MokkiNote",
		"Origin":           "http://127.0.0.1:8080",
	}, cookies)
	if refOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid CSRF refresh, got %d: %s", refOK.Code, refOK.Body.String())
	}
	var refEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(refOK.Body.Bytes(), &refEnv)
	accessToken := refEnv.Data.AccessToken

	// 5. Preferences optimistic locking (ETag + 409 REVISION_CONFLICT).
	prefGet := doJSONReq(srv, "GET", "/api/v1/me/preferences", nil, map[string]string{"Authorization": "Bearer " + accessToken}, nil)
	if prefGet.Code != http.StatusOK || prefGet.Header().Get("ETag") != `"1"` {
		t.Fatalf("GET preferences code=%d etag=%q", prefGet.Code, prefGet.Header().Get("ETag"))
	}
	prefPatch1 := doJSONReq(srv, "PATCH", "/api/v1/me/preferences", map[string]any{
		"appearance": "dark",
		"palette":    "ocean",
	}, map[string]string{
		"Authorization": "Bearer " + accessToken,
		"If-Match":      `"1"`,
	}, nil)
	if prefPatch1.Code != http.StatusOK || prefPatch1.Header().Get("ETag") != `"2"` {
		t.Fatalf("PATCH preferences #1 code=%d etag=%q body=%s", prefPatch1.Code, prefPatch1.Header().Get("ETag"), prefPatch1.Body.String())
	}
	// Stale revision 1 MUST return 409 REVISION_CONFLICT with serverSnapshot.
	prefConflict := doJSONReq(srv, "PATCH", "/api/v1/me/preferences", map[string]any{
		"appearance":       "light",
		"expectedRevision": 1,
	}, map[string]string{"Authorization": "Bearer " + accessToken}, nil)
	if prefConflict.Code != http.StatusConflict || !strings.Contains(prefConflict.Body.String(), `"REVISION_CONFLICT"`) || !strings.Contains(prefConflict.Body.String(), `"serverSnapshot"`) {
		t.Fatalf("expected 409 REVISION_CONFLICT with serverSnapshot, got %d: %s", prefConflict.Code, prefConflict.Body.String())
	}

	// 6. PAT creation works with JWT, PAT works for /me, PAT is FORBIDDEN (403) on /auth/2fa/setup.
	patRec := doJSONReq(srv, "POST", "/api/v1/auth/tokens", map[string]any{"name": "automation"}, map[string]string{"Authorization": "Bearer " + accessToken}, nil)
	if patRec.Code != http.StatusCreated {
		t.Fatalf("create PAT %d: %s", patRec.Code, patRec.Body.String())
	}
	var patEnv struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(patRec.Body.Bytes(), &patEnv)
	patMe := doJSONReq(srv, "GET", "/api/v1/auth/me", nil, map[string]string{"Authorization": "Bearer " + patEnv.Data.Token}, nil)
	if patMe.Code != http.StatusOK {
		t.Fatalf("PAT GET /auth/me expected 200, got %d", patMe.Code)
	}
	pat2FA := doJSONReq(srv, "POST", "/api/v1/auth/2fa/setup", nil, map[string]string{"Authorization": "Bearer " + patEnv.Data.Token}, nil)
	if pat2FA.Code != http.StatusForbidden {
		t.Fatalf("PAT POST /auth/2fa/setup expected 403, got %d", pat2FA.Code)
	}

	// 7. Full HTTP 2FA flow: setup -> enable -> login (428) -> verify (200).
	setupRec := doJSONReq(srv, "POST", "/api/v1/auth/2fa/setup", nil, map[string]string{"Authorization": "Bearer " + accessToken}, nil)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("2fa setup %d: %s", setupRec.Code, setupRec.Body.String())
	}
	var setupEnv struct {
		Data struct {
			Secret string `json:"secret"`
		} `json:"data"`
	}
	_ = json.Unmarshal(setupRec.Body.Bytes(), &setupEnv)
	code1, _ := totp.GenerateCodeCustom(setupEnv.Data.Secret, fc.Now(), totp.ValidateOpts{
		Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	enRec := doJSONReq(srv, "POST", "/api/v1/auth/2fa/enable", map[string]any{"code": code1}, map[string]string{"Authorization": "Bearer " + accessToken}, nil)
	if enRec.Code != http.StatusOK {
		t.Fatalf("2fa enable %d: %s", enRec.Code, enRec.Body.String())
	}

	fc.Advance(30 * time.Second)
	loginRec := doJSONReq(srv, "POST", "/api/v1/auth/login", map[string]any{
		"username": "owner",
		"password": "OwnerStrong#2026!",
	}, nil, nil)
	if loginRec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 TWO_FACTOR_REQUIRED, got %d: %s", loginRec.Code, loginRec.Body.String())
	}
	var tfErrEnv struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				ChallengeToken string `json:"challengeToken"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &tfErrEnv)
	if tfErrEnv.Error.Code != "TWO_FACTOR_REQUIRED" || tfErrEnv.Error.Details.ChallengeToken == "" {
		t.Fatalf("unexpected 428 body: %s", loginRec.Body.String())
	}

	code2, _ := totp.GenerateCodeCustom(setupEnv.Data.Secret, fc.Now(), totp.ValidateOpts{
		Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	verifyRec := doJSONReq(srv, "POST", "/api/v1/auth/2fa/verify", map[string]any{
		"code": code2,
	}, map[string]string{
		"Authorization": "Bearer " + tfErrEnv.Error.Details.ChallengeToken,
	}, nil)
	if verifyRec.Code != http.StatusOK {
		t.Fatalf("2fa verify %d: %s", verifyRec.Code, verifyRec.Body.String())
	}
}
