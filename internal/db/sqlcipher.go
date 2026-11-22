package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	sqlcipher "github.com/mutecomm/go-sqlcipher/v4"

	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

var (
	ErrDatabaseLockedOrWrongKey = errors.New("failed to unlock SQLCipher database (wrong key or corrupted file)")
	ErrInvalidSQLitePath        = errors.New("invalid SQLite filesystem path")
	ErrPlaintextHeaderDetected  = errors.New("plaintext SQLite header detected on encrypted database")
)

const sqlitePlaintextMagic = "SQLite format 3\x00"

// Store manages the encrypted SQLCipher dual-pool (single-writer WritePool + concurrent ReadPool).
type Store struct {
	dbPath    string
	writePool *sql.DB
	readPool  *sql.DB
	writeMu   sync.Mutex
}

type sqlcipherConnector struct {
	dsn string
	drv *sqlcipher.SQLiteDriver
}

func (c *sqlcipherConnector) Connect(_ context.Context) (driver.Conn, error) {
	return c.drv.Open(c.dsn)
}

func (c *sqlcipherConnector) Driver() driver.Driver {
	return c.drv
}

// SQLiteFileURI converts a local filesystem path into a safe SQLite file: URI.
// Rejects existing file: URIs and Windows UNC paths to prevent parameter injection.
func SQLiteFileURI(path string, query url.Values) (string, error) {
	if strings.TrimSpace(path) == "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(path)), "file:") {
		return "", ErrInvalidSQLitePath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidSQLitePath, err)
	}
	if strings.HasPrefix(abs, `\\`) {
		return "", ErrInvalidSQLitePath
	}
	uriPath := filepath.ToSlash(abs)
	if filepath.VolumeName(abs) != "" {
		uriPath = "/" + uriPath
	}
	u := &url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: query.Encode(),
	}
	return u.String(), nil
}

// Open opens an encrypted SQLCipher 4 database at dbPath using the 32-byte raw dekDB,
// enforcing Fail-Closed (S3) and DATABASE_SPEC.md §2.1 PRAGMA sequence.
func Open(ctx context.Context, dbPath string, dekDB [32]byte) (*Store, error) {
	if isAllZero(dekDB[:]) {
		return nil, ErrDatabaseLockedOrWrongKey
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve db path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir db dir: %w", err)
	}

	// Detect existing non-empty file to guarantee fail-closed semantics without creating/truncating.
	existingNonEmpty := false
	if info, statErr := os.Stat(absPath); statErr == nil && info.Size() > 0 {
		existingNonEmpty = true
	}

	dekHex := hex.EncodeToString(dekDB[:])

	writeMode := "rwc"
	if existingNonEmpty {
		writeMode = "rw"
	}
	writeURI, err := SQLiteFileURI(absPath, url.Values{
		"mode":                    {writeMode},
		"_pragma_key":             {fmt.Sprintf("x'%s'", dekHex)},
		"_pragma_cipher_page_size": {"4096"},
	})
	if err != nil {
		return nil, err
	}

	writePool := openEncryptedPool(writeURI, false)
	writePool.SetMaxOpenConns(1)
	writePool.SetMaxIdleConns(1)

	// Immediate Fail-Closed verification before opening ReadPool.
	var tableCount int
	if err := writePool.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master;").Scan(&tableCount); err != nil {
		_ = writePool.Close()
		return nil, fmt.Errorf("%w: %v", ErrDatabaseLockedOrWrongKey, err)
	}

	// ReadPool opens with mode=rw so SQLite WAL readers can attach/map the -shm index,
	// while PRAGMA query_only = ON strictly enforces read-only queries in ConnectHook.
	readURI, err := SQLiteFileURI(absPath, url.Values{
		"mode":                     {"rw"},
		"_pragma_key":              {fmt.Sprintf("x'%s'", dekHex)},
		"_pragma_cipher_page_size": {"4096"},
	})
	if err != nil {
		_ = writePool.Close()
		return nil, err
	}
	readPool := openEncryptedPool(readURI, true)
	maxReads := runtime.NumCPU()
	if maxReads < 2 {
		maxReads = 2
	}
	if maxReads > 8 {
		maxReads = 8
	}
	readPool.SetMaxOpenConns(maxReads)
	readPool.SetMaxIdleConns(maxReads)

	if err := readPool.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master;").Scan(&tableCount); err != nil {
		_ = readPool.Close()
		_ = writePool.Close()
		return nil, fmt.Errorf("%w: verify read pool: %v", ErrDatabaseLockedOrWrongKey, err)
	}

	return &Store{
		dbPath:    absPath,
		writePool: writePool,
		readPool:  readPool,
	}, nil
}

func openEncryptedPool(dsn string, readOnly bool) *sql.DB {
	drv := &sqlcipher.SQLiteDriver{
		ConnectHook: func(conn *sqlcipher.SQLiteConn) error {
			// PRAGMA key and cipher_page_size=4096 have already been applied by go-sqlcipher
			// before its internal PRAGMA locking_mode/synchronous calls; SQLCipher 4.4.2
			// defaults to cipher_compatibility=4, plaintext_header_size=0, memory_security=ON.
			// Fail-Closed verification BEFORE any WAL or schema-touching PRAGMA.
			if _, err := conn.Exec("SELECT count(*) FROM sqlite_master;", nil); err != nil {
				return fmt.Errorf("%w: %v", ErrDatabaseLockedOrWrongKey, err)
			}

			runtimeStmts := []string{
				"PRAGMA foreign_keys = ON",
				"PRAGMA busy_timeout = 10000",
				"PRAGMA temp_store = MEMORY",
				"PRAGMA mmap_size = 0",
			}
			if readOnly {
				runtimeStmts = append(runtimeStmts, "PRAGMA query_only = ON")
			} else {
				runtimeStmts = append(runtimeStmts,
					"PRAGMA journal_mode = WAL",
					"PRAGMA synchronous = NORMAL",
					"PRAGMA wal_autocheckpoint = 1000",
				)
			}
			for _, stmt := range runtimeStmts {
				if _, err := conn.Exec(stmt, nil); err != nil {
					return err
				}
			}
			return nil
		},
	}
	return sql.OpenDB(&sqlcipherConnector{dsn: dsn, drv: drv})
}

// OpenLegacyReadOnly opens an unencrypted SQLite 3 database snapshot (already copied to an
// isolated temp directory per S16) in strict read-only mode using the same SQLCipher binary.
func OpenLegacyReadOnly(ctx context.Context, snapshotPath string) (*sql.DB, error) {
	info, err := os.Stat(snapshotPath)
	if err != nil {
		return nil, fmt.Errorf("stat legacy snapshot: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() < 16 {
		return nil, errors.New("legacy snapshot is not a valid SQLite file")
	}

	uri, err := SQLiteFileURI(snapshotPath, url.Values{"mode": {"ro"}})
	if err != nil {
		return nil, err
	}
	drv := &sqlcipher.SQLiteDriver{
		ConnectHook: func(conn *sqlcipher.SQLiteConn) error {
			for _, stmt := range []string{
				"PRAGMA foreign_keys = OFF",
				"PRAGMA query_only = ON",
				"PRAGMA busy_timeout = 10000",
				"PRAGMA temp_store = MEMORY",
				"PRAGMA mmap_size = 0",
			} {
				if _, err := conn.Exec(stmt, nil); err != nil {
					return err
				}
			}
			return nil
		},
	}
	db := sql.OpenDB(&sqlcipherConnector{dsn: uri, drv: drv})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	var ok string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check;").Scan(&ok); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("legacy sqlite quick_check failed: %w", err)
	}
	if !strings.EqualFold(ok, "ok") {
		_ = db.Close()
		return nil, fmt.Errorf("legacy sqlite integrity failed: %s", ok)
	}
	return db, nil
}

// DBPath returns the absolute path of the SQLCipher database file.
func (s *Store) DBPath() string {
	return s.dbPath
}

// Reader returns the read-only WAL connection pool for concurrent queries.
func (s *Store) Reader() *sql.DB {
	return s.readPool
}

// Writer returns the single-writer connection pool (prefer WithWriteTx for writes).
func (s *Store) Writer() *sql.DB {
	return s.writePool
}

// Close cleanly closes both ReadPool and WritePool.
func (s *Store) Close() error {
	var errR, errW error
	if s.readPool != nil {
		errR = s.readPool.Close()
	}
	if s.writePool != nil {
		errW = s.writePool.Close()
	}
	if errW != nil {
		return errW
	}
	return errR
}

// WithWriteTx serializes writes on WritePool inside an explicit BEGIN IMMEDIATE transaction.
func (s *Store) WithWriteTx(ctx context.Context, fn func(ctx context.Context, conn *sql.Conn) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	conn, err := s.writePool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire write conn: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE;"); err != nil {
		return fmt.Errorf("begin immediate: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK;")
		}
	}()

	if err := fn(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT;"); err != nil {
		return fmt.Errorf("commit write tx: %w", err)
	}
	committed = true
	return nil
}

// CipherVersion returns the active SQLCipher runtime version string (PRAGMA cipher_version).
func (s *Store) CipherVersion(ctx context.Context) (string, error) {
	var ver string
	if err := s.readPool.QueryRowContext(ctx, "PRAGMA cipher_version;").Scan(&ver); err != nil {
		return "", err
	}
	return strings.TrimSpace(ver), nil
}

// IntegrityCheck verifies both SQLCipher page HMAC integrity and SQLite B-tree/FK integrity.
func (s *Store) IntegrityCheck(ctx context.Context) error {
	rows, err := s.readPool.QueryContext(ctx, "PRAGMA cipher_integrity_check;")
	if err != nil {
		return fmt.Errorf("cipher_integrity_check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		var msg string
		_ = rows.Scan(&msg)
		return fmt.Errorf("cipher_integrity_check failed: %s", msg)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	var res string
	if err := s.readPool.QueryRowContext(ctx, "PRAGMA integrity_check;").Scan(&res); err != nil {
		return fmt.Errorf("integrity_check: %w", err)
	}
	if !strings.EqualFold(res, "ok") {
		return fmt.Errorf("integrity_check failed: %s", res)
	}

	fkRows, err := s.readPool.QueryContext(ctx, "PRAGMA foreign_key_check;")
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	defer fkRows.Close()
	if fkRows.Next() {
		return errors.New("foreign_key_check reported constraint violations")
	}
	return fkRows.Err()
}

// BackupEncrypted creates a consistent encrypted backup via SQLCipher VACUUM INTO (S5),
// verifying the resulting file does not carry a plaintext SQLite header.
func (s *Store) BackupEncrypted(ctx context.Context, destPath string) (string, error) {
	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o700); err != nil {
		return "", err
	}
	tmpDest := absDest + ".tmp"
	_ = os.Remove(tmpDest)

	escaped := strings.ReplaceAll(tmpDest, "'", "''")
	s.writeMu.Lock()
	_, execErr := s.writePool.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s';", escaped))
	s.writeMu.Unlock()
	if execErr != nil {
		_ = os.Remove(tmpDest)
		return "", fmt.Errorf("vacuum into encrypted backup: %w", execErr)
	}

	if err := AssertEncryptedHeader(tmpDest); err != nil {
		_ = os.Remove(tmpDest)
		return "", err
	}
	sum, err := fileSHA256(tmpDest)
	if err != nil {
		_ = os.Remove(tmpDest)
		return "", err
	}
	if err := os.Rename(tmpDest, absDest); err != nil {
		_ = os.Remove(tmpDest)
		return "", err
	}
	return sum, nil
}

// AssertEncryptedHeader verifies that path does NOT begin with "SQLite format 3\x00".
func AssertEncryptedHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr [16]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return err
	}
	if string(hdr[:]) == sqlitePlaintextMagic {
		return ErrPlaintextHeaderDetected
	}
	return nil
}

// RekeyDatabase performs offline SQLCipher PRAGMA rekey on a copy (S4 & B1 compliant).
// The server MUST be stopped before invoking this maintenance function.
// Returns the new manifest and a newly generated RecoveryKey (empty if preserveRecoveryKey was used).
func RekeyDatabase(ctx context.Context, dbPath, manifestPath string, kekMaster [32]byte, preserveRecoveryKey string) (*mrypto.KeyManifest, string, error) {
	absDB, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, "", err
	}
	oldManifest, oldKeys, err := mrypto.OpenManifest(manifestPath, kekMaster)
	if err != nil {
		return nil, "", err
	}
	defer oldKeys.Zero()

	// 1. Open source DB, verify integrity, create clean checkpointed copy via VACUUM INTO.
	srcStore, err := Open(ctx, absDB, oldKeys.DEKDB)
	if err != nil {
		return nil, "", err
	}
	if err := srcStore.IntegrityCheck(ctx); err != nil {
		_ = srcStore.Close()
		return nil, "", fmt.Errorf("source integrity check failed: %w", err)
	}
	workCopy := absDB + ".rekey.work"
	_ = os.Remove(workCopy)
	if _, err := srcStore.BackupEncrypted(ctx, workCopy); err != nil {
		_ = srcStore.Close()
		return nil, "", fmt.Errorf("create rekey working copy: %w", err)
	}
	if err := srcStore.Close(); err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}

	// 2. Generate new DEK_db and build new manifest (B1: either preserve or generate new RecoveryKey).
	newDekDB, err := mrypto.GenerateRandomKey32()
	if err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}
	defer clear(newDekDB[:])

	newManifest, newRecoveryKey, err := mrypto.BuildRekeyedManifest(oldManifest, kekMaster, newDekDB, oldKeys.KEKAttach, preserveRecoveryKey)
	if err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}

	// 3. Rekey the working copy using PRAGMA rekey.
	workStore, err := Open(ctx, workCopy, oldKeys.DEKDB)
	if err != nil {
		_ = os.Remove(workCopy)
		return nil, "", fmt.Errorf("open working copy for rekey: %w", err)
	}
	newDekHex := hex.EncodeToString(newDekDB[:])
	if _, err := workStore.Writer().ExecContext(ctx, fmt.Sprintf("PRAGMA rekey = \"x'%s'\";", newDekHex)); err != nil {
		_ = workStore.Close()
		_ = os.Remove(workCopy)
		return nil, "", fmt.Errorf("pragma rekey failed: %w", err)
	}
	_, _ = workStore.Writer().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);")
	if err := workStore.Close(); err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}
	_ = os.Remove(workCopy + "-wal")
	_ = os.Remove(workCopy + "-shm")

	// 4. Reopen working copy with NEW DEK, verify cipher_integrity_check & integrity_check,
	//    and if a new RecoveryKey was generated (B1), reset recovery_key_confirmed = 0.
	verifyStore, err := Open(ctx, workCopy, newDekDB)
	if err != nil {
		_ = os.Remove(workCopy)
		return nil, "", fmt.Errorf("reopen rekeyed copy failed: %w", err)
	}
	if err := verifyStore.IntegrityCheck(ctx); err != nil {
		_ = verifyStore.Close()
		_ = os.Remove(workCopy)
		return nil, "", fmt.Errorf("rekeyed copy integrity failed: %w", err)
	}
	if newRecoveryKey != "" {
		err = verifyStore.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
			_, e := conn.ExecContext(ctx, `UPDATE instance_bootstrap SET recovery_key_confirmed = 0 WHERE singleton = 1`)
			return e
		})
		if err != nil {
			_ = verifyStore.Close()
			_ = os.Remove(workCopy)
			return nil, "", fmt.Errorf("reset recovery confirmation flag: %w", err)
		}
		_, _ = verifyStore.Writer().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);")
	}
	if err := verifyStore.Close(); err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}
	_ = os.Remove(workCopy + "-wal")
	_ = os.Remove(workCopy + "-shm")

	if err := AssertEncryptedHeader(workCopy); err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}

	// 5. Atomically persist manifest and swap DB file (cleaning old WAL/SHM sidecars).
	if err := mrypto.WriteManifestAtomic(manifestPath, newManifest); err != nil {
		_ = os.Remove(workCopy)
		return nil, "", err
	}
	_ = os.Remove(absDB + "-wal")
	_ = os.Remove(absDB + "-shm")
	if err := os.Rename(workCopy, absDB); err != nil {
		return nil, "", fmt.Errorf("replace database file after rekey: %w", err)
	}
	return newManifest, newRecoveryKey, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isAllZero(b []byte) bool {
	var acc byte
	for _, v := range b {
		acc |= v
	}
	return acc == 0
}
