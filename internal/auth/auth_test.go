package auth

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

type testEnv struct {
	store        *db.Store
	cfg          *config.Config
	keys         mrypto.UnlockedKeys
	manifest     *mrypto.KeyManifest
	recoveryKey  string
	setupToken   string
	clock        *FakeClock
	svc          *Service
	dbPath       string
	manifestPath string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "data", "mokkinote.db")
	manifestPath := filepath.Join(tmp, "keys", "key-manifest.json")

	kek, _ := mrypto.GenerateRandomKey32()
	m, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	cfg := &config.Config{
		DataDir:      filepath.Join(tmp, "data"),
		DBPath:       dbPath,
		ManifestPath: manifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	fc := NewFakeClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	svc := NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	setupToken, err := svc.EnsureBootstrapRow(ctx, "")
	if err != nil || setupToken == "" {
		t.Fatalf("EnsureBootstrapRow: token=%q err=%v", setupToken, err)
	}
	t.Cleanup(func() {
		_ = store.Close()
		keys.Zero()
	})
	return &testEnv{
		store:        store,
		cfg:          cfg,
		keys:         keys,
		manifest:     m,
		recoveryKey:  recKey,
		setupToken:   setupToken,
		clock:        fc,
		svc:          svc,
		dbPath:       dbPath,
		manifestPath: manifestPath,
	}
}

func TestBootstrapConcurrentRace_S12(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// M4: Non-HTTPS non-loopback rejected before claiming bootstrap.
	_, err := env.svc.InitAdmin(ctx, BootstrapInitRequest{
		SetupToken:       env.setupToken,
		Username:         "admin01",
		Password:         "StrongPass#2026!",
		InstanceTimezone: "Asia/Shanghai",
	}, "198.51.100.5", "web", "test-agent", false)
	if !errors.Is(err, ErrInsecureTransport) {
		t.Fatalf("expected ErrInsecureTransport (M4), got %v", err)
	}

	// 20 concurrent goroutines race InitAdmin with the same valid setup token (TC-SEC-S12).
	const workers = 20
	var wins atomic.Int32
	var locked atomic.Int32
	var wg sync.WaitGroup
	startCh := make(chan struct{})

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			res, e := env.svc.InitAdmin(ctx, BootstrapInitRequest{
				SetupToken:       env.setupToken,
				Username:         "admin01",
				DisplayName:      "Admin",
				Password:         "StrongPass#2026!",
				InstanceTimezone: "Asia/Shanghai",
			}, "127.0.0.1", "web", "race-test", true)
			if e == nil && res != nil {
				wins.Add(1)
				if res.RecoveryKey != env.recoveryKey {
					t.Errorf("winner did not receive expected RecoveryKey")
				}
				return
			}
			if errors.Is(e, ErrBootstrapLocked) {
				locked.Add(1)
			} else {
				t.Errorf("worker %d unexpected error: %v", idx, e)
			}
		}(i)
	}
	close(startCh)
	wg.Wait()

	if wins.Load() != 1 || locked.Load() != workers-1 {
		t.Fatalf("expected 1 winner and %d ErrBootstrapLocked, got wins=%d locked=%d", workers-1, wins.Load(), locked.Load())
	}

	// Acknowledge recovery key sets recovery_key_confirmed = 1.
	st, _ := env.svc.GetBootstrapStatus(ctx)
	if !st.Initialized || st.RecoveryKeyConfirmed {
		t.Fatalf("unexpected bootstrap status before ack: %+v", st)
	}
	if err := env.svc.AcknowledgeRecovery(ctx, "ignored", env.recoveryKey); err != nil {
		t.Fatalf("AcknowledgeRecovery: %v", err)
	}
	st2, _ := env.svc.GetBootstrapStatus(ctx)
	if !st2.RecoveryKeyConfirmed {
		t.Fatal("expected recoveryKeyConfirmed=true after ack")
	}
}

func TestTwoFactorConcurrentReplayCAS_M8_AndOfflineReset(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	initRes, err := env.svc.InitAdmin(ctx, BootstrapInitRequest{
		SetupToken:       env.setupToken,
		Username:         "alice",
		Password:         "AliceStrong#2026!",
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "browser", true)
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}

	setup, err := env.svc.SetupTwoFactor(ctx, initRes.User.ID, "alice")
	if err != nil {
		t.Fatalf("SetupTwoFactor: %v", err)
	}
	code1, err := totp.GenerateCodeCustom(setup.Secret, env.clock.Now(), totp.ValidateOpts{
		Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		t.Fatal(err)
	}
	recCodes, err := env.svc.EnableTwoFactor(ctx, initRes.User.ID, code1)
	if err != nil || len(recCodes) != 10 {
		t.Fatalf("EnableTwoFactor: len=%d err=%v", len(recCodes), err)
	}

	// Advance 30s to next TOTP window.
	env.clock.Advance(30 * time.Second)

	// Step 1 login returns TwoFactorChallengeError (428).
	_, err = env.svc.Login(ctx, "alice", "AliceStrong#2026!", "Laptop", "web", "127.0.0.1", "browser")
	var chErr *TwoFactorChallengeError
	if !errors.As(err, &chErr) {
		t.Fatalf("expected TwoFactorChallengeError, got %v", err)
	}

	// M8: One wrong TOTP code does NOT burn challengeToken!
	if _, err := env.svc.VerifyTwoFactor(ctx, chErr.ChallengeToken, "000000", "Laptop", "web", "127.0.0.1", "browser"); !errors.Is(err, ErrInvalidTwoFactor) {
		t.Fatalf("expected ErrInvalidTwoFactor on wrong code, got %v", err)
	}

	// 10-goroutine concurrent replay of the SAME TOTP window code (TC-SEC-S14): exact 1 winner!
	code2, _ := totp.GenerateCodeCustom(setup.Secret, env.clock.Now(), totp.ValidateOpts{
		Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	// Generate 10 distinct challenge tokens so the atomic SQL CAS on user_totp.last_used_step is directly exercised.
	const n = 10
	tokens := make([]string, n)
	tokens[0] = chErr.ChallengeToken // proves M8 retryability on the first token too!
	for i := 1; i < n; i++ {
		_, e := env.svc.Login(ctx, "alice", "AliceStrong#2026!", "Laptop", "web", "127.0.0.1", "browser")
		var c2 *TwoFactorChallengeError
		if !errors.As(e, &c2) {
			t.Fatalf("login %d expected challenge, got %v", i, e)
		}
		tokens[i] = c2.ChallengeToken
	}

	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(tok string) {
			defer wg.Done()
			<-start
			if res, e := env.svc.VerifyTwoFactor(ctx, tok, code2, "Laptop", "web", "127.0.0.1", "browser"); e == nil && res != nil {
				wins.Add(1)
			}
		}(tokens[i])
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected exact 1 winner on concurrent TOTP replay CAS, got %d", wins.Load())
	}

	// Advance past the TOTP rate-limit lockout triggered by the 9 rejected concurrent replays.
	env.clock.Advance(20 * time.Minute)

	// Recovery code single-use consumption (TC-SEC-S14-B).
	_, err = env.svc.Login(ctx, "alice", "AliceStrong#2026!", "Phone", "web", "127.0.0.1", "browser")
	var chRec *TwoFactorChallengeError
	_ = errors.As(err, &chRec)
	resRec, err := env.svc.VerifyTwoFactor(ctx, chRec.ChallengeToken, recCodes[0], "Phone", "web", "127.0.0.1", "browser")
	if err != nil {
		t.Fatalf("recovery code login failed: %v", err)
	}
	// Replaying the exact same recovery code MUST fail.
	_, err = env.svc.Login(ctx, "alice", "AliceStrong#2026!", "Phone2", "web", "127.0.0.1", "browser")
	var chRec2 *TwoFactorChallengeError
	_ = errors.As(err, &chRec2)
	if _, err := env.svc.VerifyTwoFactor(ctx, chRec2.ChallengeToken, recCodes[0], "Phone2", "web", "127.0.0.1", "browser"); !errors.Is(err, ErrInvalidTwoFactor) {
		t.Fatalf("expected replayed recovery code rejected, got %v", err)
	}

	// Create PAT and verify OfflineResetTwoFactor revokes both sessions and PATs.
	pat, err := env.svc.CreatePAT(ctx, initRes.User.ID, "cli-test", nil)
	if err != nil {
		t.Fatalf("CreatePAT: %v", err)
	}
	if _, err := env.svc.AuthenticateBearer(ctx, pat.Token); err != nil {
		t.Fatalf("PAT should work before reset: %v", err)
	}
	if _, err := OfflineResetTwoFactor(ctx, env.store, "alice"); err != nil {
		t.Fatalf("OfflineResetTwoFactor: %v", err)
	}
	if _, err := env.svc.AuthenticateBearer(ctx, resRec.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected session JWT revoked after OfflineResetTwoFactor, got %v", err)
	}
	if _, err := env.svc.AuthenticateBearer(ctx, pat.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected PAT revoked after OfflineResetTwoFactor, got %v", err)
	}
	// Login now succeeds directly without 2FA.
	if _, err := env.svc.Login(ctx, "alice", "AliceStrong#2026!", "AfterReset", "web", "127.0.0.1", "browser"); err != nil {
		t.Fatalf("expected direct login after OfflineResetTwoFactor, got %v", err)
	}
}

func TestPersistentRateLimitAcrossRestartAndMediaTicketRevocation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	initRes, err := env.svc.InitAdmin(ctx, BootstrapInitRequest{
		SetupToken:       env.setupToken,
		Username:         "bob",
		Password:         "BobStrong#2026!!",
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "browser", true)
	if err != nil {
		t.Fatal(err)
	}

	// 5 wrong password attempts from attacker IP 203.0.113.7 lock ONLY (203.0.113.7, bob).
	for i := range 5 {
		_, e := env.svc.Login(ctx, "bob", "WrongPass#9999!", "Attacker", "web", "203.0.113.7", "curl")
		if i < 4 && !errors.Is(e, ErrInvalidCredentials) {
			t.Fatalf("attempt %d expected ErrInvalidCredentials, got %v", i+1, e)
		}
	}
	// 6th attempt from same attacker IP returns RateLimitError (429).
	_, err = env.svc.Login(ctx, "bob", "BobStrong#2026!!", "Attacker", "web", "203.0.113.7", "curl")
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("expected RateLimitError on attacker IP, got %v", err)
	}
	// Legitimate user on different IP is NOT locked out (M2 anti-DoS isolation).
	legitRes, err := env.svc.Login(ctx, "bob", "BobStrong#2026!!", "HomePC", "web", "198.51.100.42", "browser")
	if err != nil {
		t.Fatalf("expected legitimate IP not locked out, got %v", err)
	}

	// Media ticket bound to attachmentID and revoked on logout (B3).
	p, err := env.svc.AuthenticateBearer(ctx, legitRes.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := env.svc.IssueMediaTicket(ctx, p, "att-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.VerifyMediaTicket(ctx, ticket, "att-123"); err != nil {
		t.Fatalf("VerifyMediaTicket valid: %v", err)
	}
	if _, err := env.svc.VerifyMediaTicket(ctx, ticket, "att-999"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for wrong attachmentID, got %v", err)
	}
	if err := env.svc.Logout(ctx, p.SessionID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.VerifyMediaTicket(ctx, ticket, "att-123"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected media ticket invalidated after logout, got %v", err)
	}

	// Simulate server restart: close & reopen SQLCipher DB, verify rate limit lockout STILL active (TC-SEC-S15)!
	_ = initRes
	_ = env.store.Close()
	reopened, err := db.Open(ctx, env.dbPath, env.keys.DEKDB)
	if err != nil {
		t.Fatalf("reopen DB: %v", err)
	}
	defer reopened.Close()
	env.store = reopened
	restartedSvc := NewService(reopened, env.cfg, &env.keys, env.manifest.RecoveryKeyFingerprint, "", env.clock)
	_, err = restartedSvc.Login(ctx, "bob", "BobStrong#2026!!", "Attacker", "web", "203.0.113.7", "curl")
	if !errors.As(err, &rlErr) {
		t.Fatalf("expected persistent RateLimitError after restart, got %v", err)
	}
}
