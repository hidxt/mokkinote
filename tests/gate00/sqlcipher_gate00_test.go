package gate00

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/tests/fixtures/mymemosgen"
)

// TestGate00_SQLCipherCGOAndFormatVerification verifies GATE-00, S2, S3, S7, S16:
// 1. SQLCipher 4 CGO driver reports a valid cipher_version and applies 0001_init.sql (30 tables/virtual tables).
// 2. Database file header is NOT "SQLite format 3\x00", and raw disk pages contain zero plaintext canaries.
// 3. Wrong key or empty key fails closed (ErrDatabaseLockedOrWrongKey) with zero byte changes to the DB file.
// 4. The exact same binary can simultaneously open an unencrypted mymemos F1 snapshot via OpenLegacyReadOnly.
func TestGate00_SQLCipherCGOAndFormatVerification(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "data", "mokkinote_gate00.db")

	dek, err := crypto.GenerateRandomKey32()
	if err != nil {
		t.Fatalf("GenerateRandomKey32: %v", err)
	}

	// 1. Open encrypted SQLCipher database and run 0001_init.sql migrations
	store, err := db.Open(ctx, dbPath, dek)
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}
	defer store.Close()

	cipherVer, err := store.CipherVersion(ctx)
	if err != nil || cipherVer == "" {
		t.Fatalf("expected non-empty PRAGMA cipher_version, got %q (err=%v)", cipherVer, err)
	}
	t.Logf("GATE-00 active SQLCipher version: %s", cipherVer)

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("store.Migrate failed: %v", err)
	}
	if err := store.IntegrityCheck(ctx); err != nil {
		t.Fatalf("store.IntegrityCheck failed: %v", err)
	}

	// Verify temp_store = MEMORY (2) per S7
	var tempStore int
	if err := store.Reader().QueryRowContext(ctx, "PRAGMA temp_store;").Scan(&tempStore); err != nil {
		t.Fatalf("query PRAGMA temp_store: %v", err)
	}
	if tempStore != 2 {
		t.Fatalf("expected PRAGMA temp_store = 2 (MEMORY), got %d", tempStore)
	}

	// Write a secret canary into instance_settings and verify active WAL encryption
	const canary = "MOKKI_SECRET_CANARY_GATE00_TOP_SECRET_998877"
	if err := store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx,
			`INSERT INTO instance_settings (key, value_json, updated_at_ms) VALUES ('canary_test', ?, 1700000000)`,
			`{"canary":"`+canary+`"}`,
		)
		return e
	}); err != nil {
		t.Fatalf("insert canary: %v", err)
	}

	// Check active .db-wal if present on disk before checkpoint: must not contain plaintext canary
	if walBytes, err := os.ReadFile(dbPath + "-wal"); err == nil && len(walBytes) > 0 {
		if bytes.Contains(walBytes, []byte(canary)) {
			t.Fatal("CRITICAL SECURITY FAILURE (S7): active .db-wal file contains plaintext canary")
		}
	}

	// Checkpoint and close store to inspect main .db file on disk
	_, _ = store.Writer().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);")
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	// 2. Verify encrypted file header and zero plaintext canary in main .db file (TC-SEC-S02-A)
	if err := db.AssertEncryptedHeader(dbPath); err != nil {
		t.Fatalf("AssertEncryptedHeader failed: %v", err)
	}
	rawDBBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("ReadFile dbPath: %v", err)
	}
	if bytes.Contains(rawDBBytes, []byte(canary)) || bytes.Contains(rawDBBytes, []byte("instance_bootstrap")) {
		t.Fatal("CRITICAL SECURITY FAILURE (S2): main .db file contains plaintext canary or table DDL")
	}
	beforeFailClosedHash := sha256.Sum256(rawDBBytes)

	// 3. Verify Fail-Closed on zero key and wrong key with zero byte modification (TC-SEC-S03-A/B)
	var zeroKey [32]byte
	if _, err := db.Open(ctx, dbPath, zeroKey); !errors.Is(err, db.ErrDatabaseLockedOrWrongKey) {
		t.Fatalf("expected ErrDatabaseLockedOrWrongKey on zero key, got %v", err)
	}
	wrongKey, err := crypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Open(ctx, dbPath, wrongKey); !errors.Is(err, db.ErrDatabaseLockedOrWrongKey) {
		t.Fatalf("expected ErrDatabaseLockedOrWrongKey on wrong key, got %v", err)
	}

	afterFailClosedBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(afterFailClosedBytes) != beforeFailClosedHash {
		t.Fatal("CRITICAL SECURITY FAILURE (S3): failed-closed open attempt modified the encrypted database file")
	}

	// 4. Reopen with valid key and simultaneously open unencrypted F1 legacy snapshot via OpenLegacyReadOnly (S16)
	reopened, err := db.Open(ctx, dbPath, dek)
	if err != nil {
		t.Fatalf("reopen with valid key failed: %v", err)
	}
	defer reopened.Close()

	f1Dir := filepath.Join(tmpDir, "f1_snapshot")
	f1, err := mymemosgen.GenerateF1V0281Full(f1Dir)
	if err != nil {
		t.Fatalf("GenerateF1V0281Full: %v", err)
	}
	legacyDB, err := db.OpenLegacyReadOnly(ctx, f1.DBPath)
	if err != nil {
		t.Fatalf("OpenLegacyReadOnly on F1 failed: %v", err)
	}
	var legacyMemoCount int
	if err := legacyDB.QueryRowContext(ctx, "SELECT count(*) FROM memo;").Scan(&legacyMemoCount); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("query legacy memo count: %v", err)
	}
	if legacyMemoCount != 25 {
		_ = legacyDB.Close()
		t.Fatalf("expected 25 rows in F1 memo table, got %d", legacyMemoCount)
	}
	// Verify query_only = ON prevents writing to the legacy snapshot
	if _, err := legacyDB.ExecContext(ctx, "DELETE FROM memo;"); err == nil {
		_ = legacyDB.Close()
		t.Fatal("expected OpenLegacyReadOnly connection to reject write statement")
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("legacyDB.Close: %v", err)
	}

	// Verify F1 snapshot SHA-256 is 100% unchanged after read-only inspection
	f1AfterBytes, err := os.ReadFile(f1.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	f1AfterSum := sha256.Sum256(f1AfterBytes)
	if hex.EncodeToString(f1AfterSum[:]) != f1.DBSHA256 {
		t.Fatalf("OpenLegacyReadOnly modified F1 snapshot file! got %s, want %s", hex.EncodeToString(f1AfterSum[:]), f1.DBSHA256)
	}
}
