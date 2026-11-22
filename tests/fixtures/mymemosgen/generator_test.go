package mymemosgen

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateAllFixturesAndVerifyIntegrity(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Verify red-line guard blocks any path under old/mymemos or old/chouchou
	if _, err := GenerateF1V0281Full(filepath.Join("..", "..", "..", "..", "old", "mymemos", "forbidden_test")); err == nil {
		t.Fatal("expected GenerateF1V0281Full to reject path inside old/mymemos")
	}
	if _, err := GenerateF1V0281Full(filepath.Join("..", "..", "..", "..", "old", "chouchou", "forbidden_test")); err == nil {
		t.Fatal("expected GenerateF1V0281Full to reject path inside old/chouchou")
	}

	// 2. Generate all 10 fixture suites in t.TempDir()
	all, err := GenerateAll(tempDir)
	if err != nil {
		t.Fatalf("GenerateAll failed: %v", err)
	}

	// 3. Verify SQLite 3 magic header ("SQLite format 3\x00") on all valid SQLite fixtures
	validDBs := []FixtureInfo{
		all.F1,
		all.F2,
		all.F3,
		all.F4,
		all.F5,
		all.F6.EmptySchemaDB,
		all.F6.LargePayloadDB,
		all.F7,
		all.F8.DirtyOrphansDB,
		all.F9,
		all.F10.UncheckpointedTriplet,
	}
	for _, fi := range validDBs {
		raw, err := os.ReadFile(fi.DBPath)
		if err != nil {
			t.Fatalf("read %s (%s): %v", fi.Code, fi.DBPath, err)
		}
		if len(raw) < 100 || string(raw[:16]) != "SQLite format 3\x00" {
			t.Fatalf("%s (%s) does not have a valid SQLite 3 header", fi.Code, fi.DBPath)
		}
		gotHash, err := fileSHA256Hex(fi.DBPath)
		if err != nil || gotHash != fi.DBSHA256 {
			t.Fatalf("%s SHA-256 mismatch: got %s, want %s", fi.Code, gotHash, fi.DBSHA256)
		}
	}

	// 4. Verify F1 local assets exist and match recorded SHA-256 checksums
	if len(all.F1.AssetChecksums) != 3 {
		t.Fatalf("F1 expected 3 local assets, got %d", len(all.F1.AssetChecksums))
	}
	for rel, wantSum := range all.F1.AssetChecksums {
		full := filepath.Join(filepath.Dir(all.F1.DBPath), filepath.FromSlash(rel))
		gotSum, err := fileSHA256Hex(full)
		if err != nil || gotSum != wantSum {
			t.Fatalf("F1 asset %s checksum mismatch: got %s, want %s (err=%v)", rel, gotSum, wantSum, err)
		}
	}

	// 5. Verify F6 zero-byte and non-SQLite edge cases
	zeroStat, err := os.Stat(all.F6.ZeroBytesDBPath)
	if err != nil || zeroStat.Size() != 0 {
		t.Fatalf("F6 zero_bytes.db expected 0 size, err=%v", err)
	}
	notSQLiteRaw, err := os.ReadFile(all.F6.NotSQLiteDBPath)
	if err != nil || strings.HasPrefix(string(notSQLiteRaw), "SQLite format 3") {
		t.Fatalf("F6 not_sqlite.db should not start with SQLite header")
	}

	// 6. Verify F10 WAL header flag (offset 18 and 19 == 2) and uncheckpointed .db-wal recovery via isolated copy
	f10Header, err := os.ReadFile(all.F10.UncheckpointedTriplet.DBPath)
	if err != nil {
		t.Fatalf("read F10 DB: %v", err)
	}
	if f10Header[18] != 2 || f10Header[19] != 2 {
		t.Fatalf("expected F10 SQLite file format write/read version bytes [18..19] to be (2, 2) for WAL mode, got (%d, %d)", f10Header[18], f10Header[19])
	}
	walStat, err := os.Stat(all.F10.UncheckpointedTriplet.WALPath)
	if err != nil || walStat.Size() == 0 {
		t.Fatalf("expected non-empty F10 .db-wal file at %s, err=%v", all.F10.UncheckpointedTriplet.WALPath, err)
	}

	// Copy F10 triplet (.db + -wal + -shm) to an isolated snapshot directory (DEC-007 / S16 rule) and verify all 15 memos are readable
	snapDir := filepath.Join(tempDir, "f10_isolated_snapshot")
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{all.F10.UncheckpointedTriplet.DBPath, all.F10.UncheckpointedTriplet.WALPath, all.F10.UncheckpointedTriplet.SHMPath} {
		if src == "" {
			continue
		}
		if b, err := os.ReadFile(src); err == nil {
			dst := filepath.Join(snapDir, filepath.Base(src))
			if err := os.WriteFile(dst, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	snapDB := filepath.Join(snapDir, filepath.Base(all.F10.UncheckpointedTriplet.DBPath))
	f10Counts := inspectFixtureCountsWithPython(t, snapDB)
	if f10Counts.MemoCount != 15 || f10Counts.AttachmentCount != 2 {
		t.Fatalf("F10 isolated WAL snapshot expected 15 memos (10 main + 5 WAL) and 2 attachments, got memos=%d attachments=%d", f10Counts.MemoCount, f10Counts.AttachmentCount)
	}

	// Verify original F10 source files were 100% untouched (SHA-256 unchanged!)
	afterDBHash, _ := fileSHA256Hex(all.F10.UncheckpointedTriplet.DBPath)
	afterWALHash, _ := fileSHA256Hex(all.F10.UncheckpointedTriplet.WALPath)
	if afterDBHash != all.F10.UncheckpointedTriplet.DBSHA256 || afterWALHash != all.F10.UncheckpointedTriplet.WALSHA256 {
		t.Fatalf("F10 source files modified! dbHash: %s vs %s, walHash: %s vs %s", afterDBHash, all.F10.UncheckpointedTriplet.DBSHA256, afterWALHash, all.F10.UncheckpointedTriplet.WALSHA256)
	}

	// 7. Verify F1 counts (25 total rows in memo = 20 top-level + 5 comments, 10 attachments, 3 users)
	f1Counts := inspectFixtureCountsWithPython(t, all.F1.DBPath)
	if f1Counts.UserCount != 3 || f1Counts.MemoCount != 25 || f1Counts.CommentRelationCount != 5 || f1Counts.AttachmentCount != 10 {
		t.Fatalf("F1 unexpected counts: %+v", f1Counts)
	}

	// 8. Verify F5 (chouchou 0.28.5) has all 26 tables
	f5Counts := inspectFixtureCountsWithPython(t, all.F5.DBPath)
	if f5Counts.TableCount != 26 {
		t.Fatalf("F5 chouchou 0.28.5 expected 26 tables, got %d", f5Counts.TableCount)
	}
}

type fixtureInspectResult struct {
	TableCount           int `json:"tableCount"`
	UserCount            int `json:"userCount"`
	MemoCount            int `json:"memoCount"`
	CommentRelationCount int `json:"commentRelationCount"`
	AttachmentCount      int `json:"attachmentCount"`
}

func inspectFixtureCountsWithPython(t *testing.T, dbPath string) fixtureInspectResult {
	t.Helper()
	py := `
import json, sqlite3, sys
p = sys.stdin.read().strip()
conn = sqlite3.connect(p)
try:
    tables = conn.execute("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").fetchone()[0]
    users = conn.execute("SELECT COUNT(*) FROM user").fetchone()[0]
    memos = conn.execute("SELECT COUNT(*) FROM memo").fetchone()[0]
    comments = conn.execute("SELECT COUNT(*) FROM memo_relation WHERE type='COMMENT'").fetchone()[0]
    atts = conn.execute("SELECT COUNT(*) FROM attachment").fetchone()[0]
    print(json.dumps({
        "tableCount": tables,
        "userCount": users,
        "memoCount": memos,
        "commentRelationCount": comments,
        "attachmentCount": atts,
    }))
finally:
    conn.close()
`
	cmd := exec.Command("python", "-c", py)
	cmd.Stdin = bytes.NewReader([]byte(dbPath))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("inspect %s failed (%v): %s", dbPath, err, string(out))
	}
	var res fixtureInspectResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("unmarshal inspect output %s: %v", string(out), err)
	}
	return res
}
