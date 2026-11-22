package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/db/migrations"
)

type migrationFile struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// Migrate applies all embedded SQL migrations in deterministic version order inside
// BEGIN IMMEDIATE transactions, verifying historical checksums and preventing downgrades.
func (s *Store) Migrate(ctx context.Context) error {
	files, err := loadMigrations()
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}

	// Ensure schema_migrations exists before reading applied versions.
	if err := s.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version         INTEGER PRIMARY KEY,
				name            TEXT    NOT NULL,
				checksum_sha256 TEXT    NOT NULL,
				applied_at_ms   INTEGER NOT NULL
			);
		`)
		return err
	}); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}

	applied, err := s.listAppliedMigrations(ctx)
	if err != nil {
		return err
	}

	maxAvailable := files[len(files)-1].Version
	for ver := range applied {
		if ver > maxAvailable {
			return fmt.Errorf("database schema version %d is newer than binary max version %d (downgrade rejected)", ver, maxAvailable)
		}
	}

	for _, mf := range files {
		if existingSum, ok := applied[mf.Version]; ok {
			if existingSum != mf.Checksum {
				return fmt.Errorf("migration %04d_%s checksum mismatch: db=%s embedded=%s", mf.Version, mf.Name, existingSum, mf.Checksum)
			}
			continue
		}

		nowMs := time.Now().UTC().UnixMilli()
		if err := s.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
			if _, err := conn.ExecContext(ctx, mf.SQL); err != nil {
				return fmt.Errorf("execute migration %04d_%s: %w", mf.Version, mf.Name, err)
			}
			if _, err := conn.ExecContext(ctx,
				`INSERT INTO schema_migrations (version, name, checksum_sha256, applied_at_ms) VALUES (?, ?, ?, ?)`,
				mf.Version, mf.Name, mf.Checksum, nowMs,
			); err != nil {
				return fmt.Errorf("record migration %04d_%s: %w", mf.Version, mf.Name, err)
			}
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) listAppliedMigrations(ctx context.Context) (map[int]string, error) {
	rows, err := s.readPool.QueryContext(ctx, `SELECT version, checksum_sha256 FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("query schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]string)
	for rows.Next() {
		var ver int
		var sum string
		if err := rows.Scan(&ver, &sum); err != nil {
			return nil, err
		}
		applied[ver] = sum
	}
	return applied, rows.Err()
}

func loadMigrations() ([]migrationFile, error) {
	entries, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("glob migrations: %w", err)
	}
	slices.Sort(entries)

	out := make([]migrationFile, 0, len(entries))
	for _, filename := range entries {
		parts := strings.SplitN(filename, "_", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid migration filename %q", filename)
		}
		ver, err := strconv.Atoi(parts[0])
		if err != nil || ver <= 0 {
			return nil, fmt.Errorf("invalid migration version in %q", filename)
		}
		raw, err := migrations.FS.ReadFile(filename)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", filename, err)
		}
		// Normalize CRLF -> LF so checksums are deterministic across Windows/Linux.
		normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
		sum := sha256.Sum256([]byte(normalized))
		out = append(out, migrationFile{
			Version:  ver,
			Name:     strings.TrimSuffix(parts[1], ".sql"),
			SQL:      normalized,
			Checksum: hex.EncodeToString(sum[:]),
		})
	}
	slices.SortFunc(out, func(a, b migrationFile) int {
		return a.Version - b.Version
	})
	return out, nil
}
