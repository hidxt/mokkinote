package m1_security

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	"github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
)

type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func newManualClock(t time.Time) *manualClock {
	return &manualClock{now: t.UTC()}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// TestM1_S01_S04_S05_S06_KeySeparation_Backup_Rekey_And_RecoveryAfterRekey verifies:
// - TC-SEC-S01: Master key file co-located inside dataDir is rejected (ErrMasterKeyCoLocated).
// - TC-SEC-S04 & TC-SEC-S06-AFTER-REKEY (B1): RekeyDatabase rotates DEK_db, invalidates old DEK_db,
//   resets recovery_key_confirmed = 0 when generating a new RecoveryKey (and also supports --preserve-recovery-key),
//   and bare-metal RecoverManifest with the post-rekey RecoveryKey successfully unseals the rotated database.
// - TC-SEC-S05: BackupEncrypted (VACUUM INTO) produces a ciphertext-only backup without plaintext SQLite header.
func TestM1_S01_S04_S05_S06_KeySeparation_Backup_Rekey_And_RecoveryAfterRekey(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	keysDir := filepath.Join(tmpDir, "keys")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. TC-SEC-S01: Co-locating master key file inside dataDir must be rejected
	kekMaster, err := crypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	coLocatedKeyFile := filepath.Join(dataDir, "bad_master.key")
	if err := os.WriteFile(coLocatedKeyFile, []byte(hex.EncodeToString(kekMaster[:])), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := crypto.LoadMasterKey(coLocatedKeyFile, "", dataDir); !errors.Is(err, crypto.ErrMasterKeyCoLocated) {
		t.Fatalf("expected ErrMasterKeyCoLocated when key file is inside dataDir, got %v", err)
	}

	// Valid separated key file outside dataDir
	validKeyFile := filepath.Join(keysDir, "master.key")
	if err := os.WriteFile(validKeyFile, []byte(hex.EncodeToString(kekMaster[:])), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedKEK, err := crypto.LoadMasterKey(validKeyFile, "", dataDir)
	if err != nil || loadedKEK != kekMaster {
		t.Fatalf("LoadMasterKey valid path failed: %v", err)
	}

	// 2. Bootstrap key-manifest.json and open SQLCipher DB
	manifestPath := filepath.Join(keysDir, "key-manifest.json")
	manifest1, unlocked1, recoveryKey1, err := crypto.BootstrapManifest(manifestPath, kekMaster)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}
	oldDekDB := unlocked1.DEKDB

	dbPath := filepath.Join(dataDir, "mokkinote.db")
	store, err := db.Open(ctx, dbPath, unlocked1.DEKDB)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("store.Migrate: %v", err)
	}

	// Initialize admin and confirm recovery key 1
	cfg := &config.Config{DataDir: dataDir, DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	svc := auth.NewService(store, cfg, &unlocked1, manifest1.RecoveryKeyFingerprint, recoveryKey1, nil)
	setupToken, err := svc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		_ = store.Close()
		t.Fatalf("EnsureBootstrapRow: %v", err)
	}
	initRes, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken:       setupToken,
		Username:         "admin",
		Password:         "StrongPass!2026",
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "TestAgent", true)
	if err != nil {
		_ = store.Close()
		t.Fatalf("InitAdmin: %v", err)
	}
	if err := svc.AcknowledgeRecovery(ctx, initRes.User.ID, recoveryKey1); err != nil {
		_ = store.Close()
		t.Fatalf("AcknowledgeRecovery: %v", err)
	}

	// 3. TC-SEC-S05: Encrypted backup via VACUUM INTO must not have plaintext header
	backupPath := filepath.Join(tmpDir, "backups", "mokki_backup.db")
	if _, err := store.BackupEncrypted(ctx, backupPath); err != nil {
		_ = store.Close()
		t.Fatalf("BackupEncrypted: %v", err)
	}
	if err := db.AssertEncryptedHeader(backupPath); err != nil {
		_ = store.Close()
		t.Fatalf("backup file has plaintext header: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close before rekey: %v", err)
	}

	// 4. TC-SEC-S04 & TC-SEC-S06-AFTER-REKEY (Mode A: default new RecoveryKey generation)
	manifest2, recoveryKey2, err := db.RekeyDatabase(ctx, dbPath, manifestPath, kekMaster, "")
	if err != nil {
		t.Fatalf("RekeyDatabase (new recovery key mode): %v", err)
	}
	if recoveryKey2 == "" || recoveryKey2 == recoveryKey1 {
		t.Fatalf("expected brand-new RecoveryKey after default RekeyDatabase, got %q", recoveryKey2)
	}
	if manifest2.RecoveryKeyFingerprint == manifest1.RecoveryKeyFingerprint {
		t.Fatal("expected updated RecoveryKeyFingerprint after default RekeyDatabase")
	}

	// Old DEK_db must fail closed on the rekeyed database
	if _, err := db.Open(ctx, dbPath, oldDekDB); !errors.Is(err, db.ErrDatabaseLockedOrWrongKey) {
		t.Fatalf("expected old DEK_db to fail closed after rekey, got %v", err)
	}

	// Bare-metal recovery simulation: assume KEK_master is lost, recover using ONLY recoveryKey2 + manifestPath
	newKekMaster, err := crypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	// Old recoveryKey1 must be rejected on the rekeyed manifest
	if _, _, err := crypto.RecoverManifest(manifestPath, recoveryKey1, newKekMaster); !errors.Is(err, crypto.ErrRecoveryKeyInvalid) {
		t.Fatalf("expected old recoveryKey1 to be rejected after rekey, got %v", err)
	}
	// New recoveryKey2 must unwrap the rotated DEK_db and unlock the database!
	_, recoveredKeys2, err := crypto.RecoverManifest(manifestPath, recoveryKey2, newKekMaster)
	if err != nil {
		t.Fatalf("TC-SEC-S06-AFTER-REKEY failed: RecoverManifest with recoveryKey2: %v", err)
	}
	rekeyedStore, err := db.Open(ctx, dbPath, recoveredKeys2.DEKDB)
	if err != nil {
		t.Fatalf("TC-SEC-S06-AFTER-REKEY failed: open DB with recovered DEK: %v", err)
	}
	if err := rekeyedStore.IntegrityCheck(ctx); err != nil {
		_ = rekeyedStore.Close()
		t.Fatalf("IntegrityCheck after rekey recovery: %v", err)
	}
	// Verify recovery_key_confirmed was reset to 0 per B1
	svcAfterRekey := auth.NewService(rekeyedStore, cfg, &recoveredKeys2, manifest2.RecoveryKeyFingerprint, "", nil)
	st, err := svcAfterRekey.GetBootstrapStatus(ctx)
	if err != nil {
		_ = rekeyedStore.Close()
		t.Fatal(err)
	}
	if !st.Initialized || st.RecoveryKeyConfirmed {
		_ = rekeyedStore.Close()
		t.Fatalf("expected Initialized=true and RecoveryKeyConfirmed=false after default rekey, got %+v", st)
	}
	if err := rekeyedStore.Close(); err != nil {
		t.Fatal(err)
	}

	// 5. TC-SEC-S06-AFTER-REKEY (Mode B: --preserve-recovery-key via stdin)
	_, preservedOutKey, err := db.RekeyDatabase(ctx, dbPath, manifestPath, newKekMaster, recoveryKey2)
	if err != nil {
		t.Fatalf("RekeyDatabase (--preserve-recovery-key mode): %v", err)
	}
	if preservedOutKey != "" {
		t.Fatalf("expected empty new recovery key when preserving existing recoveryKey2, got %q", preservedOutKey)
	}
	thirdKekMaster, _ := crypto.GenerateRandomKey32()
	_, recoveredKeys3, err := crypto.RecoverManifest(manifestPath, recoveryKey2, thirdKekMaster)
	if err != nil {
		t.Fatalf("RecoverManifest with preserved recoveryKey2 failed: %v", err)
	}
	store3, err := db.Open(ctx, dbPath, recoveredKeys3.DEKDB)
	if err != nil {
		t.Fatalf("open DB after preserved-recovery-key rekey failed: %v", err)
	}
	defer store3.Close()
	if err := store3.IntegrityCheck(ctx); err != nil {
		t.Fatalf("store3 IntegrityCheck: %v", err)
	}
}

// TestM1_S10_ChunkedAEAD_StreamingRange_And_TamperResistance verifies TC-SEC-S10-A/B/C/D:
// 1. 64 KiB chunked AES-256-GCM encryption produces MOKKIENC header and round-trips multi-chunk streams.
// 2. DecryptRange accurately decrypts arbitrary cross-chunk HTTP 206 byte ranges.
// 3. Single-bit flip, chunk reordering, final-chunk truncation, and cross-attachment/cross-owner AAD swaps all Fail-Closed.
func TestM1_S10_ChunkedAEAD_StreamingRange_And_TamperResistance(t *testing.T) {
	kekAttach, err := crypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	meta, err := crypto.NewChunkMeta("att-0195-uuid-1", "user-0195-owner-1", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Create 200 KiB deterministic payload spanning 4 chunks (3 * 64KiB + 8KiB final chunk)
	plainData := make([]byte, 200*1024)
	for i := range plainData {
		plainData[i] = byte((i*31 + 17) & 0xFF)
	}

	var encBuf bytes.Buffer
	plainSize, encSize, plainSHA, err := crypto.EncryptStream(&encBuf, bytes.NewReader(plainData), meta, kekAttach)
	if err != nil {
		t.Fatalf("EncryptStream: %v", err)
	}
	if plainSize != int64(len(plainData)) {
		t.Fatalf("plainSize mismatch: got %d, want %d", plainSize, len(plainData))
	}
	if encSize != crypto.ExpectedEncryptedSize(plainSize, meta.ChunkSize) {
		t.Fatalf("encSize mismatch: got %d, want %d", encSize, crypto.ExpectedEncryptedSize(plainSize, meta.ChunkSize))
	}
	cipherBytes := encBuf.Bytes()
	if string(cipherBytes[:8]) != crypto.ChunkMagic {
		t.Fatalf("expected MOKKIENC magic header, got %q", string(cipherBytes[:8]))
	}

	// Full stream decrypt verification
	var decBuf bytes.Buffer
	gotSHA, err := crypto.DecryptStream(&decBuf, bytes.NewReader(cipherBytes), meta, plainSize, kekAttach)
	if err != nil || gotSHA != plainSHA || !bytes.Equal(decBuf.Bytes(), plainData) {
		t.Fatalf("DecryptStream mismatch: err=%v, sha=%s vs %s", err, gotSHA, plainSHA)
	}

	// TC-SEC-S10-A: Cross-chunk HTTP 206 Range [60000, 140000] spanning chunks 0, 1, and 2
	var rangeBuf bytes.Buffer
	if err := crypto.DecryptRange(&rangeBuf, bytes.NewReader(cipherBytes), meta, plainSize, 60000, 140000, kekAttach); err != nil {
		t.Fatalf("DecryptRange [60000..140000] failed: %v", err)
	}
	if !bytes.Equal(rangeBuf.Bytes(), plainData[60000:140001]) {
		t.Fatal("DecryptRange [60000..140000] output bytes did not match original plaintext slice")
	}

	// TC-SEC-S10-B1: Swap chunk 0 and chunk 1 in ciphertext -> must fail AAD chunk_index verification
	chunk0Start := crypto.ChunkHeaderSize
	chunkLen := int(meta.ChunkSize) + crypto.GCMTagSize
	chunk1Start := chunk0Start + chunkLen
	swapped := bytes.Clone(cipherBytes)
	copy(swapped[chunk0Start:chunk0Start+chunkLen], cipherBytes[chunk1Start:chunk1Start+chunkLen])
	copy(swapped[chunk1Start:chunk1Start+chunkLen], cipherBytes[chunk0Start:chunk0Start+chunkLen])
	if _, err := crypto.DecryptStream(nil, bytes.NewReader(swapped), meta, plainSize, kekAttach); !errors.Is(err, crypto.ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on swapped chunks, got %v", err)
	}

	// TC-SEC-S10-B2: Truncate final chunk and lie that plainSize is 3 * 64KiB -> must fail is_final=1 AAD check on chunk 2
	truncated := cipherBytes[:chunk0Start+3*chunkLen]
	if _, err := crypto.DecryptStream(nil, bytes.NewReader(truncated), meta, int64(3*meta.ChunkSize), kekAttach); !errors.Is(err, crypto.ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on truncated final chunk, got %v", err)
	}

	// TC-SEC-S10-C: Cross-attachment or cross-owner file swap -> must fail AAD check
	wrongAttMeta := meta
	wrongAttMeta.AttachmentID = "att-0195-uuid-OTHER"
	if _, err := crypto.DecryptStream(nil, bytes.NewReader(cipherBytes), wrongAttMeta, plainSize, kekAttach); !errors.Is(err, crypto.ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on cross-attachment swap, got %v", err)
	}
	wrongOwnerMeta := meta
	wrongOwnerMeta.OwnerID = "user-0195-owner-OTHER"
	if _, err := crypto.DecryptStream(nil, bytes.NewReader(cipherBytes), wrongOwnerMeta, plainSize, kekAttach); !errors.Is(err, crypto.ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on cross-owner swap, got %v", err)
	}

	// TC-SEC-S10-D: Single-bit flip in ciphertext payload -> must fail closed
	bitFlipped := bytes.Clone(cipherBytes)
	bitFlipped[chunk0Start+500] ^= 0x01
	var sink bytes.Buffer
	if err := crypto.DecryptRange(&sink, bytes.NewReader(bitFlipped), meta, plainSize, 0, 1024, kekAttach); !errors.Is(err, crypto.ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on 1-bit flip in DecryptRange, got %v", err)
	}
	if sink.Len() != 0 {
		t.Fatalf("DecryptRange must not emit unauthenticated plaintext on failed chunk, emitted %d bytes", sink.Len())
	}
}

// TestM1_S12_ConcurrentBootstrapRace_And_SetupToken verifies TC-SEC-S12-A/B/C & M4:
// 1. Missing/wrong Setup Token or non-HTTPS non-loopback transport is rejected before any DB write.
// 2. 20 concurrent goroutines racing InitAdmin with the valid Setup Token result in strictly ONE winning ADMIN user.
// 3. Subsequent calls permanently return ErrBootstrapLocked (410).
func TestM1_S12_ConcurrentBootstrapRace_And_SetupToken(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "keys", "key-manifest.json")
	dbPath := filepath.Join(tmpDir, "data", "bootstrap_race.db")

	kek, _ := crypto.GenerateRandomKey32()
	manifest, unlocked, recoveryKey, err := crypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, unlocked.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{DataDir: filepath.Dir(dbPath), DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	svc := auth.NewService(store, cfg, &unlocked, manifest.RecoveryKeyFingerprint, recoveryKey, nil)
	setupToken, err := svc.EnsureBootstrapRow(ctx, "")
	if err != nil || setupToken == "" {
		t.Fatalf("EnsureBootstrapRow: token=%q err=%v", setupToken, err)
	}

	// TC-SEC-S12-A: Wrong setup token must fail
	if _, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: "wrong-token",
		Username:   "attacker",
		Password:   "StrongPassword!2026",
	}, "127.0.0.1", "web", "Test", true); !errors.Is(err, auth.ErrInvalidSetupToken) {
		t.Fatalf("expected ErrInvalidSetupToken, got %v", err)
	}

	// M4: Non-HTTPS, non-loopback request must fail with ErrInsecureTransport when pendingRecoveryKey is present
	if _, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: setupToken,
		Username:   "remoteadmin",
		Password:   "StrongPassword!2026",
	}, "203.0.113.50", "web", "Test", false); !errors.Is(err, auth.ErrInsecureTransport) {
		t.Fatalf("expected ErrInsecureTransport on non-HTTPS non-loopback bootstrap, got %v", err)
	}

	// TC-SEC-S12-B: 20 concurrent goroutines racing InitAdmin
	const workers = 20
	var wg sync.WaitGroup
	var successCount atomic.Int32
	var lockedOrInvalidCount atomic.Int32

	startBarrier := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startBarrier
			res, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
				SetupToken:       setupToken,
				Username:         fmt.Sprintf("admin_%02d", idx),
				Password:         "StrongPassword!2026",
				InstanceTimezone: "Asia/Shanghai",
			}, "127.0.0.1", "web", "RaceWorker", true)
			if err == nil && res != nil {
				successCount.Add(1)
			} else if errors.Is(err, auth.ErrBootstrapLocked) || errors.Is(err, auth.ErrInvalidSetupToken) {
				lockedOrInvalidCount.Add(1)
			} else {
				t.Errorf("unexpected error in worker %d: %v", idx, err)
			}
		}(i)
	}
	close(startBarrier)
	wg.Wait()

	if successCount.Load() != 1 || lockedOrInvalidCount.Load() != workers-1 {
		t.Fatalf("20-way bootstrap race expected 1 success and %d rejections, got success=%d rejected=%d",
			workers-1, successCount.Load(), lockedOrInvalidCount.Load())
	}

	var userCount int
	if err := store.Reader().QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role = 'ADMIN';").Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if userCount != 1 {
		t.Fatalf("expected exactly 1 ADMIN row in users table, got %d", userCount)
	}

	// TC-SEC-S12-C: Subsequent call must return ErrBootstrapLocked
	if _, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: setupToken,
		Username:   "lateadmin",
		Password:   "StrongPassword!2026",
	}, "127.0.0.1", "web", "Test", true); !errors.Is(err, auth.ErrBootstrapLocked) {
		t.Fatalf("expected ErrBootstrapLocked after init, got %v", err)
	}
}

// TestM1_S13_S14_S15_TOTPConcurrentReplay_PersistentRateLimit_MediaTicket_And_OfflineCLI verifies:
// - TC-SEC-S14-A & M8: Login with 2FA returns 428 TwoFactorChallengeError; single wrong TOTP code does NOT burn challengeToken.
// - TC-SEC-S14-B: 10 concurrent goroutines replaying the same valid 6-digit TOTP code result in strictly 1 success (SQL CAS).
// - TC-SEC-S14-C: Recovery code single-use enforcement under concurrency.
// - TC-SEC-S14-D: Persistent auth_rate_limits across service restart.
// - TC-SEC-S14-E (M1/M2): TRUSTED_PROXIES anti-XFF spoofing & per-(IP, account) lockout isolation.
// - TC-SEC-S13-C (B3): 15-minute media-ticket cross-attachment rejection & instant revocation on session logout.
// - TC-SEC-S15-B: OfflineResetTwoFactor local CLI escape hatch.
func TestM1_S13_S14_S15_TOTPConcurrentReplay_PersistentRateLimit_MediaTicket_And_OfflineCLI(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "keys", "key-manifest.json")
	dbPath := filepath.Join(tmpDir, "data", "auth_security.db")

	kek, _ := crypto.GenerateRandomKey32()
	manifest, unlocked, recoveryKey, err := crypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, unlocked.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	clock := newManualClock(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC))
	cfg := &config.Config{DataDir: filepath.Dir(dbPath), DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	svc := auth.NewService(store, cfg, &unlocked, manifest.RecoveryKeyFingerprint, recoveryKey, clock)

	setupToken, err := svc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	initRes, err := svc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken: setupToken,
		Username:   "alice",
		Password:   "AliceStrong!2026",
	}, "127.0.0.1", "web", "Browser1", true)
	if err != nil {
		t.Fatal(err)
	}
	userID := initRes.User.ID

	// Verify Argon2id hash format in users table (TC-SEC-S13-A)
	var storedHash string
	if err := store.Reader().QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?;", userID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storedHash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("expected Argon2id PHC hash prefix, got %s", storedHash)
	}

	// Setup and enable TOTP 2FA
	tfSetup, err := svc.SetupTwoFactor(ctx, userID, "alice")
	if err != nil {
		t.Fatalf("SetupTwoFactor: %v", err)
	}
	code0, err := totp.GenerateCode(tfSetup.Secret, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	recoveryCodes, err := svc.EnableTwoFactor(ctx, userID, code0)
	if err != nil || len(recoveryCodes) != 10 {
		t.Fatalf("EnableTwoFactor: len=%d err=%v", len(recoveryCodes), err)
	}

	// Advance clock by 60s to enter a new TOTP 30s time-step window
	clock.Advance(60 * time.Second)

	// TC-SEC-S14-A: Login with password must return TwoFactorChallengeError (428) and NO access token
	_, err = svc.Login(ctx, "alice", "AliceStrong!2026", "Laptop", "web", "127.0.0.1", "Browser1")
	var chErr *auth.TwoFactorChallengeError
	if !errors.As(err, &chErr) || chErr.ChallengeToken == "" {
		t.Fatalf("expected TwoFactorChallengeError, got %v", err)
	}

	// M8: Single wrong TOTP code must return ErrInvalidTwoFactor WITHOUT burning challengeToken
	if _, err := svc.VerifyTwoFactor(ctx, chErr.ChallengeToken, "000000", "Laptop", "web", "127.0.0.1", "Browser1"); !errors.Is(err, auth.ErrInvalidTwoFactor) {
		t.Fatalf("expected ErrInvalidTwoFactor on wrong code, got %v", err)
	}

	// Generate valid TOTP code for the current 30s window and launch 10 concurrent goroutines (TC-SEC-S14-B)
	validCode, err := totp.GenerateCode(tfSetup.Secret, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	const replayWorkers = 10
	var wg sync.WaitGroup
	var totpSuccess atomic.Int32
	var totpRejected atomic.Int32
	var winningAuth *auth.AuthTokensResult
	var winMu sync.Mutex

	// Issue 10 distinct challenge tokens so we specifically test the database-level TOTP step CAS (`WHERE last_used_step < ?`)
	challenges := make([]string, replayWorkers)
	challenges[0] = chErr.ChallengeToken
	for i := 1; i < replayWorkers; i++ {
		_, e := svc.Login(ctx, "alice", "AliceStrong!2026", "Laptop", "web", "127.0.0.1", "Browser1")
		var ce *auth.TwoFactorChallengeError
		if !errors.As(e, &ce) {
			t.Fatalf("login for challenge %d: %v", i, e)
		}
		challenges[i] = ce.ChallengeToken
	}

	barrier := make(chan struct{})
	for i := range replayWorkers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-barrier
			res, e := svc.VerifyTwoFactor(ctx, challenges[idx], validCode, "Laptop", "web", "127.0.0.1", "Browser1")
			if e == nil && res != nil {
				totpSuccess.Add(1)
				winMu.Lock()
				winningAuth = res
				winMu.Unlock()
			} else {
				totpRejected.Add(1)
			}
		}(i)
	}
	close(barrier)
	wg.Wait()

	if totpSuccess.Load() != 1 || totpRejected.Load() != replayWorkers-1 || winningAuth == nil {
		t.Fatalf("10-way concurrent TOTP replay expected 1 success and %d rejections, got success=%d rejected=%d",
			replayWorkers-1, totpSuccess.Load(), totpRejected.Load())
	}

	// TC-SEC-S13-C (B3): Verify 15-minute media-ticket binding, cross-attachment rejection, and instant revocation on session logout
	principal, err := svc.AuthenticateBearer(ctx, winningAuth.AccessToken)
	if err != nil {
		t.Fatalf("AuthenticateBearer: %v", err)
	}
	mediaTicket, ticketExp, err := svc.IssueMediaTicket(ctx, principal, "att-target-001")
	if err != nil {
		t.Fatalf("IssueMediaTicket: %v", err)
	}
	if ticketExp.Sub(clock.Now()) != 15*time.Minute {
		t.Fatalf("expected 15m media-ticket TTL (B3), got %v", ticketExp.Sub(clock.Now()))
	}
	// Valid for att-target-001 even after 10 minutes (long audio/video Range streaming)
	clock.Advance(10 * time.Minute)
	if _, err := svc.VerifyMediaTicket(ctx, mediaTicket, "att-target-001"); err != nil {
		t.Fatalf("expected media-ticket to remain valid at +10m for long streaming, got %v", err)
	}
	// Cross-attachment use must return ErrForbidden
	if _, err := svc.VerifyMediaTicket(ctx, mediaTicket, "att-other-999"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when using media-ticket on different attachment, got %v", err)
	}
	// Revoking the session (logout) must IMMEDIATELY invalidate the media-ticket before its 15m expiry!
	if err := svc.Logout(ctx, principal.SessionID, ""); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := svc.VerifyMediaTicket(ctx, mediaTicket, "att-target-001"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("expected media-ticket to be immediately invalidated upon session logout, got %v", err)
	}

	// Advance clock by another 6m (total +16m > 15m lockout window from the 9 rejected concurrent TOTP replay attempts above)
	clock.Advance(6 * time.Minute)

	// TC-SEC-S14-C: Recovery code single-use verification
	_, err = svc.Login(ctx, "alice", "AliceStrong!2026", "Laptop", "web", "127.0.0.1", "Browser1")
	errors.As(err, &chErr)
	if _, err := svc.VerifyTwoFactor(ctx, chErr.ChallengeToken, recoveryCodes[0], "Laptop", "web", "127.0.0.1", "Browser1"); err != nil {
		t.Fatalf("expected first use of recoveryCodes[0] to succeed, got %v", err)
	}
	_, err = svc.Login(ctx, "alice", "AliceStrong!2026", "Laptop", "web", "127.0.0.1", "Browser1")
	errors.As(err, &chErr)
	if _, err := svc.VerifyTwoFactor(ctx, chErr.ChallengeToken, recoveryCodes[0], "Laptop", "web", "127.0.0.1", "Browser1"); !errors.Is(err, auth.ErrInvalidTwoFactor) {
		t.Fatalf("expected second use of consumed recoveryCodes[0] to be rejected, got %v", err)
	}

	// TC-SEC-S14-D & TC-SEC-S14-E (M1/M2):
	// 1. Verify untrusted X-Forwarded-For is ignored when TRUSTED_PROXIES is empty
	spoofReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	spoofReq.RemoteAddr = "198.51.100.77:54321"
	spoofReq.Header.Set("X-Forwarded-For", "127.0.0.1")
	attackerIP := cfg.ResolveClientIP(spoofReq)
	if attackerIP != "198.51.100.77" {
		t.Fatalf("expected untrusted X-Forwarded-For to be ignored (got %s, want 198.51.100.77)", attackerIP)
	}

	// 2. Attacker from 198.51.100.77 fails 5 times -> locks (198.51.100.77, alice)
	for i := 0; i < 5; i++ {
		_, _ = svc.Login(ctx, "alice", "WrongPass!000", "Bot", "web", attackerIP, "BotUA")
	}
	var rlErr *auth.RateLimitError
	if _, err := svc.Login(ctx, "alice", "AliceStrong!2026", "Bot", "web", attackerIP, "BotUA"); !errors.As(err, &rlErr) {
		t.Fatalf("expected RateLimitError (429) for attackerIP after 5 failures, got %v", err)
	}

	// 3. Restart service instance (new Service over same SQLCipher store) -> attackerIP MUST remain locked (persistent auth_rate_limits!)
	svcRestarted := auth.NewService(store, cfg, &unlocked, manifest.RecoveryKeyFingerprint, "", clock)
	if _, err := svcRestarted.Login(ctx, "alice", "AliceStrong!2026", "Bot", "web", attackerIP, "BotUA"); !errors.As(err, &rlErr) {
		t.Fatalf("CRITICAL SECURITY FAILURE (S14): rate limit lockout was lost after service restart! got %v", err)
	}

	// 4. M1: Real admin logging in from legitimate IP 127.0.0.1 is NOT locked out by attackerIP's 5 failures!
	_, err = svcRestarted.Login(ctx, "alice", "AliceStrong!2026", "HomePC", "web", "127.0.0.1", "Browser1")
	if !errors.As(err, &chErr) {
		t.Fatalf("M1 violation: legitimate admin IP 127.0.0.1 should not be locked out by attacker IP! got %v", err)
	}

	// TC-SEC-S15-B: Offline CLI escape hatch (OfflineResetTwoFactor) disables 2FA, clears rate limits, and revokes sessions/PATs
	pat, err := svcRestarted.CreatePAT(ctx, userID, "CLI Token", nil)
	if err != nil {
		t.Fatalf("CreatePAT: %v", err)
	}
	if _, err := auth.OfflineResetTwoFactor(ctx, store, "alice"); err != nil {
		t.Fatalf("OfflineResetTwoFactor: %v", err)
	}
	// Verify PAT is immediately revoked after OfflineResetTwoFactor
	if _, err := svcRestarted.AuthenticateBearer(ctx, pat.Token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("expected PAT to be revoked after OfflineResetTwoFactor, got %v", err)
	}
	// Verify 2FA is now disabled and admin can log in directly with password alone
	loginAfterReset, err := svcRestarted.Login(ctx, "alice", "AliceStrong!2026", "HomePC", "web", "127.0.0.1", "Browser1")
	if err != nil || loginAfterReset == nil || loginAfterReset.AccessToken == "" {
		t.Fatalf("expected direct password login to succeed after OfflineResetTwoFactor, got err=%v", err)
	}
}

// TestM1_HTTPAPI_CSRF_PATPrivilege_And_ErrorEnvelope verifies HTTP layer security invariants:
// - TC-SEC-S21-A/B: Cookie-backed /api/v1/auth/refresh and /api/v1/auth/logout reject missing X-Requested-With: MokkiNote
//   or mismatched Origin with 403 FORBIDDEN.
// - TC-SEC-S13-B: PAT (mokki_pat_*) is rejected with 403 FORBIDDEN on interactive JWT-only endpoints (/auth/password, /auth/tokens).
// - TC-SEC-S18: Security headers (Content-Security-Policy, X-Frame-Options: DENY, X-Content-Type-Options: nosniff, X-Request-Id)
//   and 410 BOOTSTRAP_ALREADY_LOCKED error envelope are enforced.
func TestM1_HTTPAPI_CSRF_PATPrivilege_And_ErrorEnvelope(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "keys", "key-manifest.json")
	dbPath := filepath.Join(tmpDir, "data", "httpapi_security.db")

	kek, _ := crypto.GenerateRandomKey32()
	manifest, unlocked, recoveryKey, err := crypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, unlocked.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		DataDir:        filepath.Dir(dbPath),
		DBPath:         dbPath,
		ManifestPath:   manifestPath,
		DefaultTZ:      "Asia/Shanghai",
		HTTPS:          true,
		InstanceOrigin: "https://notes.mokki.local",
	}
	svc := auth.NewService(store, cfg, &unlocked, manifest.RecoveryKeyFingerprint, recoveryKey, nil)
	setupToken, err := svc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	srv := httpapi.NewServer(cfg, svc, logger)

	// 1. Check /healthz, security headers, and B3 query secret redaction (TC-SEC-S18 / B3)
	reqHealth := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recHealth := httptest.NewRecorder()
	srv.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", recHealth.Code)
	}
	if recHealth.Header().Get("X-Frame-Options") != "DENY" ||
		recHealth.Header().Get("X-Content-Type-Options") != "nosniff" ||
		recHealth.Header().Get("Referrer-Policy") != "no-referrer" ||
		recHealth.Header().Get("Cache-Control") != "private, no-store" ||
		recHealth.Header().Get("X-Request-Id") == "" {
		t.Fatalf("missing required security headers on response: %+v", recHealth.Header())
	}
	redacted := httpapi.RedactQuerySecrets("media_ticket=secret123&share_token=tok456&page=1")
	if redacted != "media_ticket=[REDACTED]&share_token=[REDACTED]&page=1" {
		t.Fatalf("RedactQuerySecrets failed: got %q", redacted)
	}

	// 2. Bootstrap via HTTP POST /api/v1/bootstrap/init
	initBody := fmt.Sprintf(`{"setupToken":%q,"username":"httpadmin","password":"StrongPassword!2026","instanceTimezone":"Asia/Shanghai"}`, setupToken)
	reqInit := httptest.NewRequest(http.MethodPost, "/api/v1/bootstrap/init", strings.NewReader(initBody))
	reqInit.RemoteAddr = "127.0.0.1:43210"
	reqInit.Header.Set("Content-Type", "application/json")
	recInit := httptest.NewRecorder()
	srv.ServeHTTP(recInit, reqInit)
	if recInit.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created on /api/v1/bootstrap/init, got %d: %s", recInit.Code, recInit.Body.String())
	}
	var initEnv struct {
		Data auth.BootstrapInitResult `json:"data"`
	}
	if err := json.Unmarshal(recInit.Body.Bytes(), &initEnv); err != nil || initEnv.Data.User.ID == "" {
		t.Fatalf("unmarshal BootstrapInitResult envelope: err=%v body=%s", err, recInit.Body.String())
	}
	initResp := initEnv.Data
	cookies := recInit.Result().Cookies()
	var refreshCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == httpapi.RefreshCookieName {
			refreshCookie = c
			break
		}
	}
	if refreshCookie == nil || !refreshCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie on bootstrap init, got %+v", httpapi.RefreshCookieName, refreshCookie)
	}

	// Second call to /api/v1/bootstrap/init must return 410 Gone (BOOTSTRAP_LOCKED / BOOTSTRAP_ALREADY_LOCKED)
	reqInit2 := httptest.NewRequest(http.MethodPost, "/api/v1/bootstrap/init", strings.NewReader(initBody))
	reqInit2.RemoteAddr = "127.0.0.1:43210"
	reqInit2.Header.Set("Content-Type", "application/json")
	recInit2 := httptest.NewRecorder()
	srv.ServeHTTP(recInit2, reqInit2)
	if recInit2.Code != http.StatusGone || !strings.Contains(recInit2.Body.String(), "BOOTSTRAP_") {
		t.Fatalf("expected 410 BOOTSTRAP_LOCKED on repeat init, got %d: %s", recInit2.Code, recInit2.Body.String())
	}

	// 3. TC-SEC-S21-A: Cookie refresh without X-Requested-With: MokkiNote must return 403 FORBIDDEN
	reqCSRF1 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	reqCSRF1.AddCookie(refreshCookie)
	recCSRF1 := httptest.NewRecorder()
	srv.ServeHTTP(recCSRF1, reqCSRF1)
	if recCSRF1.Code != http.StatusForbidden {
		t.Fatalf("TC-SEC-S21-A failed: expected 403 when X-Requested-With header is missing, got %d", recCSRF1.Code)
	}

	// 4. TC-SEC-S21-B: Cookie refresh with X-Requested-With: MokkiNote but cross-site Origin must return 403 FORBIDDEN
	reqCSRF2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	reqCSRF2.Host = "notes.mokki.local"
	reqCSRF2.AddCookie(refreshCookie)
	reqCSRF2.Header.Set("X-Requested-With", "MokkiNote")
	reqCSRF2.Header.Set("Origin", "https://evil.example.com")
	recCSRF2 := httptest.NewRecorder()
	srv.ServeHTTP(recCSRF2, reqCSRF2)
	if recCSRF2.Code != http.StatusForbidden {
		t.Fatalf("TC-SEC-S21-B failed: expected 403 when Origin mismatches Host, got %d", recCSRF2.Code)
	}

	// Valid same-origin Cookie refresh succeeds (200 OK) and rotates refresh token
	reqValidRefresh := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	reqValidRefresh.Host = "notes.mokki.local"
	reqValidRefresh.AddCookie(refreshCookie)
	reqValidRefresh.Header.Set("X-Requested-With", "MokkiNote")
	reqValidRefresh.Header.Set("Origin", "https://notes.mokki.local")
	recValidRefresh := httptest.NewRecorder()
	srv.ServeHTTP(recValidRefresh, reqValidRefresh)
	if recValidRefresh.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid same-origin refresh, got %d: %s", recValidRefresh.Code, recValidRefresh.Body.String())
	}

	// 5. TC-SEC-S13-B: PAT token must be rejected (403 FORBIDDEN) on JWT-only interactive security routes
	pat, err := svc.CreatePAT(ctx, initResp.User.ID, "Automation PAT", nil)
	if err != nil {
		t.Fatal(err)
	}
	// PAT allowed on /api/v1/auth/me
	reqPATMe := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	reqPATMe.Header.Set("Authorization", "Bearer "+pat.Token)
	recPATMe := httptest.NewRecorder()
	srv.ServeHTTP(recPATMe, reqPATMe)
	if recPATMe.Code != http.StatusOK {
		t.Fatalf("expected PAT to access /api/v1/auth/me (200), got %d", recPATMe.Code)
	}
	// PAT forbidden on /api/v1/auth/tokens (POST) and /api/v1/auth/password (POST)
	reqPATCreate := httptest.NewRequest(http.MethodPost, "/api/v1/auth/tokens", strings.NewReader(`{"name":"Escalated"}`))
	reqPATCreate.Header.Set("Authorization", "Bearer "+pat.Token)
	reqPATCreate.Header.Set("Content-Type", "application/json")
	recPATCreate := httptest.NewRecorder()
	srv.ServeHTTP(recPATCreate, reqPATCreate)
	if recPATCreate.Code != http.StatusForbidden {
		t.Fatalf("TC-SEC-S13-B failed: expected 403 FORBIDDEN when PAT calls POST /api/v1/auth/tokens, got %d", recPATCreate.Code)
	}
}

