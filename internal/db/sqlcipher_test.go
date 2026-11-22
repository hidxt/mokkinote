package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sqlcipher "github.com/mutecomm/go-sqlcipher/v4"

	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

func TestSQLCipherEncryptionFailClosedMigrationAndBackup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "mokkinote.db")

	dek1, _ := mrypto.GenerateRandomKey32()
	dekWrong, _ := mrypto.GenerateRandomKey32()

	store, err := Open(ctx, dbPath, dek1)
	if err != nil {
		t.Fatalf("Open encrypted DB: %v", err)
	}

	cipherVer, err := store.CipherVersion(ctx)
	if err != nil || !strings.HasPrefix(cipherVer, "4.") {
		t.Fatalf("expected SQLCipher 4.x cipher_version, got %q err=%v", cipherVer, err)
	}

	// Apply embedded 0001_init.sql migration twice (must be idempotent).
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate #1: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate #2 (idempotent): %v", err)
	}

	// Insert sensitive canary text into encrypted DB.
	const canary = "MOKKINOTE_TOP_SECRET_CANARY_99118822"
	err = store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO instance_settings (key, value_json, updated_at_ms)
			VALUES ('canary_test', ?, 1700000000000)
		`, `{"secret":"`+canary+`"}`)
		return e
	})
	if err != nil {
		t.Fatalf("insert canary: %v", err)
	}

	// Encrypted backup via VACUUM INTO (S5).
	backupPath := filepath.Join(tmp, "backup.db")
	backupHash, err := store.BackupEncrypted(ctx, backupPath)
	if err != nil || backupHash == "" {
		t.Fatalf("BackupEncrypted: hash=%q err=%v", backupHash, err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// S2: Verify ciphertext header != SQLite plaintext magic AND zero canary plaintext in raw bytes.
	if err := AssertEncryptedHeader(dbPath); err != nil {
		t.Fatalf("AssertEncryptedHeader: %v", err)
	}
	rawDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte(canary)) {
		t.Fatal("plaintext canary found in raw SQLCipher database file!")
	}
	origSHA := sha256.Sum256(rawDB)

	// S3: Opening with wrong key MUST fail closed AND leave file SHA-256 unchanged.
	if _, err := Open(ctx, dbPath, dekWrong); !errors.Is(err, ErrDatabaseLockedOrWrongKey) {
		t.Fatalf("expected ErrDatabaseLockedOrWrongKey, got %v", err)
	}
	rawAfterWrong, _ := os.ReadFile(dbPath)
	if sha256.Sum256(rawAfterWrong) != origSHA {
		t.Fatal("wrong-key open modified database file bytes (S3 violation)")
	}

	// Verify backup opens cleanly with dek1 and contains the canary row.
	bStore, err := Open(ctx, backupPath, dek1)
	if err != nil {
		t.Fatalf("Open backup with dek1: %v", err)
	}
	var gotVal string
	if err := bStore.Reader().QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key = 'canary_test'`).Scan(&gotVal); err != nil {
		t.Fatalf("read backup canary: %v", err)
	}
	if !strings.Contains(gotVal, canary) {
		t.Fatalf("unexpected backup value: %q", gotVal)
	}
	_ = bStore.Close()
}

func TestOpenLegacyReadOnlyInSameSQLCipherProcess(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	legacyPath := filepath.Join(tmp, "legacy_mymemos.db")

	// Create a real unencrypted SQLite 3 database without PRAGMA key.
	uri, err := SQLiteFileURI(legacyPath, url.Values{"mode": {"rwc"}})
	if err != nil {
		t.Fatal(err)
	}
	rawDB := sql.OpenDB(&sqlcipherConnector{dsn: uri, drv: &sqlcipher.SQLiteDriver{}})
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE memo (id INTEGER PRIMARY KEY, content TEXT); INSERT INTO memo (id, content) VALUES (1, 'hello legacy');`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	_ = rawDB.Close()

	// Verify it starts with plaintext SQLite header.
	if err := AssertEncryptedHeader(legacyPath); !errors.Is(err, ErrPlaintextHeaderDetected) {
		t.Fatalf("expected plaintext SQLite header on legacy db, got %v", err)
	}

	// Open via OpenLegacyReadOnly and confirm reads succeed while writes are strictly rejected.
	ro, err := OpenLegacyReadOnly(ctx, legacyPath)
	if err != nil {
		t.Fatalf("OpenLegacyReadOnly: %v", err)
	}
	defer ro.Close()

	var content string
	if err := ro.QueryRowContext(ctx, `SELECT content FROM memo WHERE id = 1`).Scan(&content); err != nil {
		t.Fatalf("read legacy memo: %v", err)
	}
	if content != "hello legacy" {
		t.Fatalf("unexpected legacy content: %q", content)
	}
	if _, err := ro.ExecContext(ctx, `INSERT INTO memo (id, content) VALUES (2, 'should fail')`); err == nil {
		t.Fatal("expected write to read-only legacy db to fail")
	}
}

func TestRekeyDatabase_DefaultAndPreserveRecoveryKey_B1(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "mokkinote.db")
	manifestPath := filepath.Join(tmp, "keys", "key-manifest.json")

	kekMaster, _ := mrypto.GenerateRandomKey32()
	_, keys1, recKey1, err := mrypto.BootstrapManifest(manifestPath, kekMaster)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}
	store, err := Open(ctx, dbPath, keys1.DEKDB)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	err = store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `INSERT INTO instance_bootstrap (singleton, initialized, setup_token_hash, setup_token_expires_ms, recovery_key_confirmed) VALUES (1, 1, '', 0, 1)`)
		return e
	})
	if err != nil {
		t.Fatalf("seed bootstrap row: %v", err)
	}
	_ = store.Close()

	// 1. Default rekey-db (B1): rotates DEK_db AND generates a NEW RecoveryKey, resetting recovery_key_confirmed=0.
	m2, recKey2, err := RekeyDatabase(ctx, dbPath, manifestPath, kekMaster, "")
	if err != nil {
		t.Fatalf("RekeyDatabase default: %v", err)
	}
	if recKey2 == "" || recKey2 == recKey1 {
		t.Fatal("expected brand new RecoveryKey on default rekey-db")
	}
	// Old DEK_db MUST fail.
	if _, err := Open(ctx, dbPath, keys1.DEKDB); !errors.Is(err, ErrDatabaseLockedOrWrongKey) {
		t.Fatalf("expected old DEK_db to fail after rekey, got %v", err)
	}
	// Old RecoveryKey MUST fail on RecoverManifest.
	kekReplacement, _ := mrypto.GenerateRandomKey32()
	if _, _, err := mrypto.RecoverManifest(manifestPath, recKey1, kekReplacement); !errors.Is(err, mrypto.ErrRecoveryKeyInvalid) {
		t.Fatalf("expected old RecoveryKey rejected after default rekey, got %v", err)
	}
	// New RecoveryKey MUST succeed (TC-SEC-S06-AFTER-REKEY).
	_, keys2, err := mrypto.RecoverManifest(manifestPath, recKey2, kekMaster)
	if err != nil {
		t.Fatalf("RecoverManifest with new recKey2: %v", err)
	}
	s2, err := Open(ctx, dbPath, keys2.DEKDB)
	if err != nil {
		t.Fatalf("Open with new DEK_db: %v", err)
	}
	var confirmed int
	if err := s2.Reader().QueryRowContext(ctx, `SELECT recovery_key_confirmed FROM instance_bootstrap WHERE singleton = 1`).Scan(&confirmed); err != nil {
		t.Fatalf("query recovery_key_confirmed: %v", err)
	}
	if confirmed != 0 {
		t.Fatalf("expected recovery_key_confirmed=0 after new RecoveryKey, got %d", confirmed)
	}
	_ = s2.Close()

	// 2. Rekey with --preserve-recovery-key (B1): preserves recKey2 while rotating DEK_db again.
	m3, recKey3, err := RekeyDatabase(ctx, dbPath, manifestPath, kekMaster, recKey2)
	if err != nil {
		t.Fatalf("RekeyDatabase preserve: %v", err)
	}
	if recKey3 != "" {
		t.Fatalf("expected empty newRecoveryKey when preserving, got %q", recKey3)
	}
	if m3.RecoveryKeyFingerprint != m2.RecoveryKeyFingerprint {
		t.Fatal("expected preserved recovery key fingerprint to remain identical")
	}
	// Preserved recKey2 still recovers new DEK_db and unlocks DB!
	_, keys3, err := mrypto.RecoverManifest(manifestPath, recKey2, kekMaster)
	if err != nil {
		t.Fatalf("RecoverManifest with preserved recKey2: %v", err)
	}
	if hex.EncodeToString(keys3.DEKDB[:]) == hex.EncodeToString(keys2.DEKDB[:]) {
		t.Fatal("expected DEK_db to rotate on preserve rekey")
	}
	s3, err := Open(ctx, dbPath, keys3.DEKDB)
	if err != nil {
		t.Fatalf("Open with keys3.DEKDB: %v", err)
	}
	_ = s3.Close()
}
