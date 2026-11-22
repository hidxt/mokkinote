package mymemosgen

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// FixtureInfo describes a generated synthetic legacy database fixture and its expected ground-truth metrics.
type FixtureInfo struct {
	Code                    string            `json:"code"`
	SchemaVersion           string            `json:"schemaVersion"`
	DBPath                  string            `json:"dbPath"`
	WALPath                 string            `json:"walPath,omitempty"`
	SHMPath                 string            `json:"shmPath,omitempty"`
	AssetsDir               string            `json:"assetsDir,omitempty"`
	DBSHA256                string            `json:"dbSha256"`
	WALSHA256               string            `json:"walSha256,omitempty"`
	AssetChecksums          map[string]string `json:"assetChecksums,omitempty"`
	ExpectedUsers           int               `json:"expectedUsers"`
	ExpectedTopLevelNotes   int               `json:"expectedTopLevelNotes"`
	ExpectedComments        int               `json:"expectedComments"`
	ExpectedReferenceLinks  int               `json:"expectedReferenceLinks"`
	ExpectedAttachments     int               `json:"expectedAttachments"`
	ExpectedReactions       int               `json:"expectedReactions"`
	ExpectedShares          int               `json:"expectedShares"`
	ExpectedOrphanItems     int               `json:"expectedOrphanItems"`
	ExpectedUnknownExtItems int               `json:"expectedUnknownExtItems"`
}

// F6Set holds the four boundary/edge fixtures for F6.
type F6Set struct {
	ZeroBytesDBPath   string      `json:"zeroBytesDbPath"`
	NotSQLiteDBPath   string      `json:"notSqliteDbPath"`
	EmptySchemaDB     FixtureInfo `json:"emptySchemaDb"`
	LargePayloadDB    FixtureInfo `json:"largePayloadDb"`
}

// F8Set holds both the logical dirty-orphan fixture and the physically corrupted B-tree page fixture.
type F8Set struct {
	DirtyOrphansDB   FixtureInfo `json:"dirtyOrphansDb"`
	CorruptedBTreeDB string      `json:"corruptedBtreeDb"`
}

// F10Set holds both the active uncheckpointed WAL triplet fixture and the missing-WAL warning fixture.
type F10Set struct {
	UncheckpointedTriplet FixtureInfo `json:"uncheckpointedTriplet"`
	MissingWALSidecarDB   string      `json:"missingWalSidecarDb"`
}

// AllFixtures aggregates all F1..F10 generated fixtures inside a temporary directory.
type AllFixtures struct {
	F1  FixtureInfo `json:"f1"`
	F2  FixtureInfo `json:"f2"`
	F3  FixtureInfo `json:"f3"`
	F4  FixtureInfo `json:"f4"`
	F5  FixtureInfo `json:"f5"`
	F6  F6Set       `json:"f6"`
	F7  FixtureInfo `json:"f7"`
	F8  F8Set       `json:"f8"`
	F9  FixtureInfo `json:"f9"`
	F10 F10Set      `json:"f10"`
}

// GenerateAll builds all 10 synthetic legacy fixtures (F1..F10) under baseTempDir.
// Callers must pass an isolated temporary directory (such as t.TempDir()); never pass old/.
func GenerateAll(baseTempDir string) (*AllFixtures, error) {
	if err := assertSafeTargetDir(baseTempDir); err != nil {
		return nil, err
	}
	f1, err := GenerateF1V0281Full(filepath.Join(baseTempDir, "F1-v0281-full"))
	if err != nil {
		return nil, fmt.Errorf("generate F1: %w", err)
	}
	f2, err := GenerateF2V0275(filepath.Join(baseTempDir, "F2-v0275-legacy"))
	if err != nil {
		return nil, fmt.Errorf("generate F2: %w", err)
	}
	f3, err := GenerateF3V0262(filepath.Join(baseTempDir, "F3-v0262-legacy"))
	if err != nil {
		return nil, fmt.Errorf("generate F3: %w", err)
	}
	f4, err := GenerateF4V0250(filepath.Join(baseTempDir, "F4-v0250-pre-rename"))
	if err != nil {
		return nil, fmt.Errorf("generate F4: %w", err)
	}
	f5, err := GenerateF5Chouchou0285(filepath.Join(baseTempDir, "F5-chouchou-v0285"))
	if err != nil {
		return nil, fmt.Errorf("generate F5: %w", err)
	}
	f6, err := GenerateF6EmptyAndEdge(filepath.Join(baseTempDir, "F6-empty-and-edge"))
	if err != nil {
		return nil, fmt.Errorf("generate F6: %w", err)
	}
	f7, err := GenerateF7MissingAssets(filepath.Join(baseTempDir, "F7-missing-assets"))
	if err != nil {
		return nil, fmt.Errorf("generate F7: %w", err)
	}
	f8, err := GenerateF8DirtyOrphans(filepath.Join(baseTempDir, "F8-dirty-orphans"))
	if err != nil {
		return nil, fmt.Errorf("generate F8: %w", err)
	}
	f9, err := GenerateF9CustomExtended(filepath.Join(baseTempDir, "F9-custom-extended"))
	if err != nil {
		return nil, fmt.Errorf("generate F9: %w", err)
	}
	f10, err := GenerateF10WALUncheckpointed(filepath.Join(baseTempDir, "F10-wal-uncheckpointed"))
	if err != nil {
		return nil, fmt.Errorf("generate F10: %w", err)
	}
	return &AllFixtures{
		F1:  f1,
		F2:  f2,
		F3:  f3,
		F4:  f4,
		F5:  f5,
		F6:  f6,
		F7:  f7,
		F8:  f8,
		F9:  f9,
		F10: f10,
	}, nil
}

func assertSafeTargetDir(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	norm := strings.ToLower(filepath.ToSlash(abs))
	if strings.Contains(norm, "/old/mymemos") || strings.Contains(norm, "/old/chouchou") {
		return fmt.Errorf("CRITICAL RED LINE: fixture generator refuses to write inside read-only old/ directory: %s", abs)
	}
	return os.MkdirAll(abs, 0o755)
}

// execSQLBatch executes a slice of SQL statements against a plaintext SQLite 3 file at dbPath.
// It uses a registered Go database/sql driver ("sqlite3" or "sqlite") if present, or falls back to Python's built-in sqlite3 module.
func execSQLBatch(dbPath string, statements []string) error {
	if err := assertSafeTargetDir(filepath.Dir(dbPath)); err != nil {
		return err
	}
	drivers := sql.Drivers()
	for _, drv := range []string{"sqlite3", "sqlite"} {
		if slices.Contains(drivers, drv) {
			db, err := sql.Open(drv, dbPath)
			if err != nil {
				return err
			}
			defer db.Close()
			if _, err := db.Exec("PRAGMA foreign_keys = OFF;"); err != nil {
				return err
			}
			for _, stmt := range statements {
				if strings.TrimSpace(stmt) == "" {
					continue
				}
				if _, err := db.Exec(stmt); err != nil {
					return fmt.Errorf("sql exec error on %s: %w\nSQL: %s", dbPath, err, stmt)
				}
			}
			return db.Close()
		}
	}
	return execSQLWithPython(dbPath, statements)
}

func execSQLWithPython(dbPath string, statements []string) error {
	payload, err := json.Marshal(struct {
		DBPath     string   `json:"db_path"`
		Statements []string `json:"statements"`
	}{
		DBPath:     dbPath,
		Statements: statements,
	})
	if err != nil {
		return err
	}
	pyScript := `
import json, sqlite3, sys
data = json.loads(sys.stdin.read())
conn = sqlite3.connect(data["db_path"], isolation_level=None)
try:
    conn.execute("PRAGMA foreign_keys = OFF;")
    for stmt in data["statements"]:
        if stmt.strip():
            conn.executescript(stmt)
finally:
    conn.close()
`
	cmd := exec.Command("python", "-c", pyScript)
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("python sqlite3 fallback failed (%v): %s", err, string(out))
	}
	return nil
}

func fileSHA256Hex(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func writeAssetFile(assetsDir, relName string, content []byte) (string, error) {
	fullPath := filepath.Join(assetsDir, filepath.FromSlash(relName))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(fullPath, content, 0o644); err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), nil
}

// GenerateF1V0281Full creates F1: complete mymemos 0.28.1 database + assets/ directory.
func GenerateF1V0281Full(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "memos_prod.db")
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return FixtureInfo{}, err
	}

	assetChecksums := make(map[string]string)
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xAEB`\x82")
	mp3Bytes := []byte("ID3\x03\x00\x00\x00\x00\x00\x0fMOKKI_VOICE_REC_SAMPLE_AUDIO_PAYLOAD")
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="40"><script>alert("xss")</script><text x="10" y="20">MokkiDiagram</text></svg>`)

	var err error
	if assetChecksums["assets/1700000001_note.png"], err = writeAssetFile(dir, "assets/1700000001_note.png", pngBytes); err != nil {
		return FixtureInfo{}, err
	}
	if assetChecksums["assets/1700000002_voice.mp3"], err = writeAssetFile(dir, "assets/1700000002_voice.mp3", mp3Bytes); err != nil {
		return FixtureInfo{}, err
	}
	if assetChecksums["assets/1700000003_diagram.svg"], err = writeAssetFile(dir, "assets/1700000003_diagram.svg", svgBytes); err != nil {
		return FixtureInfo{}, err
	}

	stmts := []string{
		LatestV0281DDL,
		// system_setting (including sensitive keys that MUST NOT leak to reports/target active secrets, and additionalScript that must be dropped)
		`INSERT INTO system_setting(name, value, description) VALUES
		('BASIC', '{"schemaVersion":"0.28.1","secretKey":"LEGACY_BASIC_SECRET_DO_NOT_LEAK"}', 'basic'),
		('GENERAL', '{"disallowUserRegistration":true,"customProfile":{"title":"MyMemos Prod","description":"Legacy Notes"},"weekStartDayOffset":1,"additionalScript":"alert(\"legacy_xss_additional_script\")"}', 'general'),
		('STORAGE', '{"storageType":"LOCAL","filepathTemplate":"assets/{timestamp}_{filename}","uploadSizeLimitMb":32,"s3Config":{"accessKeyId":"AKIA_LEGACY_ID","accessKeySecret":"S3_GLOBAL_SECRET_DO_NOT_LEAK","endpoint":"https://s3.example.com","region":"us-east-1","bucket":"legacy-bucket"}}', 'storage'),
		('MEMO_RELATED', '{"contentLengthLimit":65536,"reactions":["👍","❤️","🎉","🚀"]}', 'memo'),
		('TAGS', '{"tags":{"secret/.*":{"backgroundColor":{"red":0.9,"green":0.3,"blue":0.3},"blurContent":true},"work/.*":{"backgroundColor":{"red":0.2,"green":0.6,"blue":0.4},"blurContent":false}}}', 'tags'),
		('NOTIFICATION', '{"email":{"enabled":true,"smtpHost":"smtp.example.com","smtpPort":587,"smtpUsername":"bot","smtpPassword":"SMTP_SECRET_DO_NOT_LEAK"}}', 'notification'),
		('AI', '{"providers":[{"id":"oa-1","title":"OpenAI","type":"OPENAI","endpoint":"https://api.openai.com/v1","apiKey":"sk-proj-LEGACY_AI_SECRET_DO_NOT_LEAK"}],"assistant":{"enabled":true,"providerId":"oa-1","model":"gpt-4o"}}', 'ai');`,

		// 3 users: ADMIN, USER, ARCHIVED USER
		`INSERT INTO user(id, created_ts, updated_ts, row_status, username, role, email, nickname, password_hash, avatar_url, description) VALUES
		(101, 1700000000, 1700000100, 'NORMAL', 'alice', 'ADMIN', 'alice@example.com', 'Alice Owner', '$2a$10$legacyBcryptHashAliceDoNotLeak00000000000000000000000', 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'Main admin'),
		(102, 1700000200, 1700000300, 'NORMAL', 'bob', 'USER', 'bob@example.com', 'Bob Writer', '$2a$10$legacyBcryptHashBobDoNotLeak0000000000000000000000000', '', 'Second user'),
		(103, 1700000400, 1700000500, 'ARCHIVED', 'charlie', 'USER', 'charlie@example.com', 'Charlie Archived', '$2a$10$legacyBcryptHashCharlieDoNotLeak000000000000000000000', '', 'Archived user');`,

		// user_setting (GENERAL, SHORTCUTS, WEBHOOKS, REFRESH_TOKENS, PERSONAL_ACCESS_TOKENS, TWO_FACTOR)
		`INSERT INTO user_setting(user_id, key, value) VALUES
		(101, 'GENERAL', '{"locale":"zh-Hans","memoVisibility":"PRIVATE","theme":"forest"}'),
		(102, 'GENERAL', '{"locale":"en","memoVisibility":"PROTECTED","theme":"midnight"}'),
		(101, 'SHORTCUTS', '{"shortcuts":[{"id":"sc-todo","title":"Incomplete Todos","filter":"has_incomplete_tasks == true"},{"id":"sc-work","title":"Work Tag","filter":"tag in [\"work/mokki\"]"}]}'),
		(101, 'WEBHOOKS', '{"webhooks":[{"id":"wh-1","title":"Build Hook","url":"https://hooks.example.com/trigger"}]}'),
		(101, 'REFRESH_TOKENS', '{"refreshTokens":[{"tokenId":"rt-legacy-1","description":"Chrome Windows"}]}'),
		(101, 'PERSONAL_ACCESS_TOKENS', '{"tokens":[{"tokenId":"pat-legacy-1","tokenHash":"PAT_HASH_SECRET_DO_NOT_LEAK","description":"Legacy CLI"}]}'),
		(101, 'TWO_FACTOR', '{"enabled":true,"secretCiphertext":"AQIDBAUGBwg=","secretNonce":"CgsMDQ4PEBES","lastUsedTimeStep":58123456,"recoveryCodes":[{"codeHash":"RECOVERY_CODE_HASH_DO_NOT_LEAK","used":false}]}');`,
	}

	// Insert 20 top-level memos (1001..1020)
	for i := 1; i <= 20; i++ {
		id := 1000 + i
		creatorID := 101
		if i > 15 {
			creatorID = 102
		}
		rowStatus := "NORMAL"
		if i == 20 {
			rowStatus = "ARCHIVED"
		}
		vis := "PRIVATE"
		if i%3 == 0 {
			vis = "PUBLIC"
		} else if i%2 == 0 {
			vis = "PROTECTED"
		}
		pinned := 0
		if i <= 2 {
			pinned = 1
		}
		content := fmt.Sprintf("# 笔记标题 %d\n这是第 %d 条旧版 mymemos 笔记，含中文、Emoji 🌿、公式 $$E=mc^2$$ 与任务：\n- [x] 已完成步骤\n- [ ] 待办步骤 %d\n```go\nfmt.Println(%d)\n```\n#work/mokki #secret/diary", i, i, i, i)
		payload := fmt.Sprintf(`{"property":{"title":"笔记标题 %d","hasLink":true,"hasTaskList":true,"hasCode":true,"hasIncompleteTasks":true},"location":{"placeholder":"Hangzhou #%d","latitude":30.2741,"longitude":120.1551},"tags":["work/mokki","secret/diary"]}`, i, i)
		ts := 1700010000 + i*3600
		stmt := fmt.Sprintf(
			"INSERT INTO memo(id, uid, creator_id, created_ts, updated_ts, row_status, content, visibility, pinned, payload) VALUES (%d, 'memo-uid-%d', %d, %d, %d, '%s', '%s', '%s', %d, '%s');",
			id, id, creatorID, ts, ts+60, rowStatus, strings.ReplaceAll(content, "'", "''"), vis, pinned, strings.ReplaceAll(payload, "'", "''"),
		)
		stmts = append(stmts, stmt)
	}

	// Insert 5 comment memos (2001..2005) in `memo` table (linked via memo_relation type='COMMENT')
	stmts = append(stmts,
		`INSERT INTO memo(id, uid, creator_id, created_ts, updated_ts, row_status, content, visibility, pinned, payload) VALUES
		(2001, 'comment-uid-2001', 102, 1700100001, 1700100001, 'NORMAL', '评论 1：针对笔记 1001 的讨论', 'PROTECTED', 0, '{}'),
		(2002, 'comment-uid-2002', 101, 1700100002, 1700100002, 'NORMAL', '评论 2：作者对笔记 1001 的补充', 'PRIVATE', 0, '{}'),
		(2003, 'comment-uid-2003', 102, 1700100003, 1700100003, 'NORMAL', '评论 3：针对笔记 1002 的回复', 'PUBLIC', 0, '{}'),
		(2004, 'comment-uid-2004', 101, 1700100004, 1700100004, 'NORMAL', '评论 4：针对笔记 1003 的回复', 'PRIVATE', 0, '{}'),
		(2005, 'comment-uid-2005', 101, 1700100005, 1700100005, 'NORMAL', '评论 5：嵌套回复评论 2001', 'PROTECTED', 0, '{}');`,

		// memo_relation: 4 REFERENCE links + 5 COMMENT links
		`INSERT INTO memo_relation(memo_id, related_memo_id, type) VALUES
		(1001, 1002, 'REFERENCE'),
		(1002, 1003, 'REFERENCE'),
		(1003, 1004, 'REFERENCE'),
		(1005, 1001, 'REFERENCE'),
		(2001, 1001, 'COMMENT'),
		(2002, 1001, 'COMMENT'),
		(2003, 1002, 'COMMENT'),
		(2004, 1003, 'COMMENT'),
		(2005, 2001, 'COMMENT');`,

		// 10 attachments covering DATABASE blob (3), LOCAL (3), S3 (1), EXTERNAL (1), Live Photo pair (2)
		`INSERT INTO attachment(id, uid, creator_id, created_ts, updated_ts, filename, blob, type, size, memo_id, storage_type, reference, payload) VALUES
		(5001, 'att-db-1', 101, 1700200001, 1700200001, 'hello_db.txt', X'48656C6C6F204D6F6B6B694E6F746520426C6F622031', 'text/plain', 22, 1001, '', '', '{}'),
		(5002, 'att-db-2', 101, 1700200002, 1700200002, 'binary_db.bin', X'000102030405060708090A0B0C0D0E0F', 'application/octet-stream', 16, 1002, 'DATABASE', '', '{}'),
		(5003, 'att-db-comment', 102, 1700200003, 1700200003, 'comment_secret.txt', X'436F6D6D656E742050726976617465204174746163686D656E74', 'text/plain', 26, 2001, '', '', '{}'),
		(5004, 'att-local-png', 101, 1700200004, 1700200004, 'note.png', NULL, 'image/png', 67, 1001, 'LOCAL', 'assets/1700000001_note.png', '{}'),
		(5005, 'att-local-mp3', 101, 1700200005, 1700200005, 'voice.mp3', NULL, 'audio/mpeg', 47, 1003, 'LOCAL', 'assets/1700000002_voice.mp3', '{}'),
		(5006, 'att-local-svg', 101, 1700200006, 1700200006, 'diagram.svg', NULL, 'image/svg+xml', 139, 1004, 'LOCAL', 'assets/1700000003_diagram.svg', '{}'),
		(5007, 'att-s3-1', 101, 1700200007, 1700200007, 'cloud_photo.jpg', NULL, 'image/jpeg', 102400, 1005, 'S3', 's3://legacy-bucket/2026/cloud_photo.jpg', '{"s3Object":{"s3Config":{"accessKeyId":"AKIA_ATT_KEY","accessKeySecret":"S3_ATT_SECRET_DO_NOT_LEAK","endpoint":"https://s3.example.com","region":"us-east-1","bucket":"legacy-bucket"},"key":"2026/cloud_photo.jpg"}}'),
		(5008, 'att-ext-1', 102, 1700200008, 1700200008, 'manual.pdf', NULL, 'application/pdf', 0, 1016, 'EXTERNAL', 'https://cdn.example.com/docs/manual.pdf', '{}'),
		(5009, 'att-live-still', 101, 1700200009, 1700200009, 'IMG_001.JPG', X'FFD8FFE000104A46494600010100000100010000FFD9', 'image/jpeg', 22, 1006, '', '', '{"motionMedia":{"family":"APPLE_LIVE_PHOTO","role":"STILL","groupId":"live-group-001","presentationTimestampUs":1500000}}'),
		(5010, 'att-live-video', 101, 1700200010, 1700200010, 'IMG_001.MOV', X'0000001466747970717420200000000071742020', 'video/quicktime', 20, 1006, '', '', '{"motionMedia":{"family":"APPLE_LIVE_PHOTO","role":"VIDEO","groupId":"live-group-001","presentationTimestampUs":1500000}}');`,

		// reaction (3 reactions: 2 on top-level memos, 1 on comment 2001)
		`INSERT INTO reaction(id, created_ts, creator_id, content_id, reaction_type) VALUES
		(701, 1700300001, 101, 'memos/memo-uid-1001', '👍'),
		(702, 1700300002, 102, 'memos/memo-uid-1001', '❤️'),
		(703, 1700300003, 101, 'memos/comment-uid-2001', '🎉');`,

		// memo_share (2 shares: 1 future expires_ts, 1 expired)
		`INSERT INTO memo_share(id, uid, memo_id, creator_id, created_ts, expires_ts) VALUES
		(801, 'share-active-token-01', 1001, 101, 1700400001, 4102444800),
		(802, 'share-expired-token-02', 1002, 101, 1700400002, 1600000000);`,

		// idp, user_identity, inbox
		`INSERT INTO idp(id, uid, name, type, identifier_filter, config) VALUES
		(901, 'idp-github-01', 'GitHub SSO', 'OAUTH2', '', '{"oauth2Config":{"clientId":"gh-client-1","clientSecret":"OAUTH_SECRET_DO_NOT_LEAK","authUrl":"https://github.com/login/oauth/authorize","tokenUrl":"https://github.com/login/oauth/access_token","userInfoUrl":"https://api.github.com/user"}}');`,
		`INSERT INTO user_identity(id, user_id, provider, extern_uid, created_ts, updated_ts) VALUES
		(951, 101, 'idp-github-01', 'gh-user-alice-99', 1700500001, 1700500001);`,
		`INSERT INTO inbox(id, created_ts, sender_id, receiver_id, status, message) VALUES
		(981, 1700600001, 102, 101, 'UNREAD', '{"type":"MEMO_COMMENT","memoComment":{"memoId":2001,"relatedMemoId":1001}}');`,
	)

	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                   "F1-v0281-full",
		SchemaVersion:          "0.28.1",
		DBPath:                 dbPath,
		AssetsDir:              assetsDir,
		DBSHA256:               dbHash,
		AssetChecksums:         assetChecksums,
		ExpectedUsers:          3,
		ExpectedTopLevelNotes:  20,
		ExpectedComments:       5,
		ExpectedReferenceLinks: 4,
		ExpectedAttachments:    10,
		ExpectedReactions:      3,
		ExpectedShares:         2,
	}, nil
}

// GenerateF2V0275 creates F2: mymemos 0.27.5 schema (no user_identity table).
func GenerateF2V0275(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "memos_v0275.db")
	stmts := []string{
		LegacyV0275DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.27.5","secretKey":"v0275-secret"}', '');`,
		`INSERT INTO user(id, username, role, email, nickname, password_hash) VALUES (11, 'owner0275', 'ADMIN', 'owner@example.com', 'Owner 0275', 'hash0275');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, pinned, payload) VALUES
		(101, 'm-0275-1', 11, 'Memo 1 from v0.27.5', 'PRIVATE', 1, '{"tags":["v0275"]}'),
		(102, 'm-0275-2', 11, 'Memo 2 from v0.27.5', 'PUBLIC', 0, '{}'),
		(201, 'c-0275-1', 11, 'Comment in v0.27.5', 'PUBLIC', 0, '{}');`,
		`INSERT INTO memo_relation(memo_id, related_memo_id, type) VALUES (101, 102, 'REFERENCE'), (201, 101, 'COMMENT');`,
		`INSERT INTO attachment(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type) VALUES (301, 'att-0275-1', 11, 'doc.txt', X'7630323735', 'text/plain', 6, 101, 'DATABASE');`,
		`INSERT INTO memo_share(uid, memo_id, creator_id) VALUES ('share-0275-1', 102, 11);`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                   "F2-v0275-legacy",
		SchemaVersion:          "0.27.5",
		DBPath:                 dbPath,
		DBSHA256:               dbHash,
		ExpectedUsers:          1,
		ExpectedTopLevelNotes:  2,
		ExpectedComments:       1,
		ExpectedReferenceLinks: 1,
		ExpectedAttachments:    1,
		ExpectedShares:         1,
	}, nil
}

// GenerateF3V0262 creates F3: mymemos 0.26.2 schema (has activity table, no memo_share, idp without uid).
func GenerateF3V0262(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "memos_v0262.db")
	stmts := []string{
		LegacyV0262DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.26.2","secretKey":"v0262-secret"}', '');`,
		`INSERT INTO user(id, username, role, email, nickname, password_hash) VALUES (11, 'owner0262', 'ADMIN', 'owner@example.com', 'Owner 0262', 'hash0262');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES
		(101, 'm-0262-parent', 11, 'Parent memo in v0.26.2', 'PRIVATE', '{}'),
		(102, 'm-0262-comment', 11, 'Comment memo in v0.26.2', 'PRIVATE', '{}');`,
		`INSERT INTO memo_relation(memo_id, related_memo_id, type) VALUES (102, 101, 'COMMENT');`,
		`INSERT INTO activity(id, creator_id, type, level, payload) VALUES (201, 11, 'MEMO_COMMENT', 'INFO', '{"memoComment":{"memoId":102,"relatedMemoId":101}}');`,
		`INSERT INTO inbox(id, sender_id, receiver_id, status, message) VALUES (301, 11, 11, 'UNREAD', '{"type":"MEMO_COMMENT","activityId":201}');`,
		`INSERT INTO idp(id, name, type, identifier_filter, config) VALUES (401, 'Legacy OAuth', 'OAUTH2', '', '{"clientId":"id","clientSecret":"SECRET_0262_DO_NOT_LEAK"}');`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                  "F3-v0262-legacy",
		SchemaVersion:         "0.26.2",
		DBPath:                dbPath,
		DBSHA256:              dbHash,
		ExpectedUsers:         1,
		ExpectedTopLevelNotes: 1,
		ExpectedComments:      1,
	}, nil
}

// GenerateF4V0250 creates F4: pre-0.26 mymemos 0.25.3 schema (table 'resource', 'memo_organizer', role 'HOST').
func GenerateF4V0250(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "memos_v0253.db")
	stmts := []string{
		LegacyV0250DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.25.3","secretKey":"v0253-secret"}', '');`,
		`INSERT INTO user(id, username, role, email, nickname, password_hash) VALUES (1, 'hostuser', 'HOST', 'host@example.com', 'Host Admin', 'hash0253');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, pinned, payload) VALUES
		(101, 'm-0253-pinned', 1, 'Memo pinned via memo_organizer in v0.25.3', 'PRIVATE', 0, '{"tags":["legacy025"]}'),
		(102, 'm-0253-normal', 1, 'Normal memo in v0.25.3', 'PUBLIC', 0, '{}');`,
		`INSERT INTO memo_organizer(memo_id, user_id, pinned) VALUES (101, 1, 1);`,
		`INSERT INTO resource(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type, reference, payload) VALUES
		(501, 'res-0253-1', 1, 'legacy_resource.txt', X'5245534F55524345', 'text/plain', 8, 101, '', '', '{}');`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                  "F4-v0250-pre-rename",
		SchemaVersion:         "0.25.3",
		DBPath:                dbPath,
		DBSHA256:              dbHash,
		ExpectedUsers:         1,
		ExpectedTopLevelNotes: 2,
		ExpectedAttachments:   1,
	}, nil
}

// GenerateF5Chouchou0285 creates F5: chouchou 0.28.5 26-table schema with niannian, ledger, crypto_key, and theme_asset data.
func GenerateF5Chouchou0285(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "chouchou_v0285.db")
	stmts := []string{
		LatestV0281DDL,
		ChouchouV0285ExtensionDDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.5","secretKey":"chouchou-secret"}', '');`,
		`INSERT INTO user(id, username, role, email, nickname, password_hash) VALUES (7, 'chouchou_owner', 'ADMIN', 'cc@example.com', 'Chouchou User', 'hash_cc');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES
		(101, 'cc-memo-1', 7, 'Normal memo in Chouchou', 'PRIVATE', '{}'),
		(102, 'cc-memo-confirmed-niannian', 7, 'Confirmed Niannian diary memo', 'PRIVATE', '{}');`,
		// 3 attachments: 1 normal memo attachment, 1 theme background image (should be filtered/archived), 1 unconfirmed niannian session image (should be filtered/archived)
		`INSERT INTO attachment(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type, payload) VALUES
		(601, 'cc-att-normal', 7, 'normal.txt', X'4E4F524D414C', 'text/plain', 6, 101, 'DATABASE', '{}'),
		(602, 'cc-att-theme-bg', 7, 'wallpaper.png', X'89504E47', 'image/png', 4, NULL, 'DATABASE', '{"themeImage":true}'),
		(603, 'cc-att-niannian-temp', 7, 'unconfirmed_chat.png', X'89504E47', 'image/png', 4, NULL, 'DATABASE', '{"niannianSessionId":"nn-sess-1"}');`,
		// Chouchou extension tables
		`INSERT INTO crypto_key(key_id, purpose, owner_id, master_key_id, nonce, ciphertext) VALUES ('dek-1', 'ledger', 7, 'mk-1', X'0102030405060708090A0B0C', X'DEADBEEF');`,
		`INSERT INTO crypto_key_slot(purpose, owner_id, active_key_id) VALUES ('ledger', 7, 'dek-1');`,
		`INSERT INTO ai_credential(provider_id, format_version, key_id, nonce, ciphertext) VALUES ('anthropic-1', 1, 'dek-1', X'0102030405060708090A0B0C', X'CAFEBABE');`,
		`INSERT INTO niannian_session(id, owner_id, title, created_ts, updated_ts) VALUES ('nn-sess-1', 7, '春日回忆', 1700000000, 1700000100);`,
		`INSERT INTO niannian_message(id, session_id, owner_id, role, content, sequence, client_message_id, created_ts) VALUES ('nn-msg-1', 'nn-sess-1', 7, 'user', '今天去了西湖', 1, 'cmsg-1', 1700000010);`,
		`INSERT INTO niannian_draft(session_id, owner_id, content, revision, created_ts, updated_ts) VALUES ('nn-sess-1', 7, '西湖游记草稿', 1, 1700000020, 1700000020);`,
		`INSERT INTO niannian_session_image(session_id, owner_id, attachment_id, created_ts) VALUES ('nn-sess-1', 7, 603, 1700000015);`,
		`INSERT INTO ledger_record(owner_id, id, payload, revision) VALUES (7, 'led-rec-1', X'AA55AA55', 1);`,
		`INSERT INTO ledger_tag(owner_id, id, payload, revision) VALUES (7, 'led-tag-1', X'BB66BB66', 1);`,
		`INSERT INTO user_theme(owner_id, attachment_id, fit, focal_x, focal_y, overlay, revision) VALUES (7, 602, 'cover', 0.5, 0.5, 0.35, 1);`,
		`INSERT INTO theme_asset(attachment_id, owner_id, state, size, expires_ts) VALUES (602, 7, 'ready', 4, 0);`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                    "F5-chouchou-v0285",
		SchemaVersion:           "0.28.5",
		DBPath:                  dbPath,
		DBSHA256:                dbHash,
		ExpectedUsers:           1,
		ExpectedTopLevelNotes:   2,
		ExpectedAttachments:     1, // 602 and 603 are theme/temp niannian images archived to legacy_import_extensions
		ExpectedUnknownExtItems: 9,
	}, nil
}

// GenerateF6EmptyAndEdge creates F6: 0-byte file, non-SQLite file, empty 0.28.1 schema DB, and large payload DB.
func GenerateF6EmptyAndEdge(dir string) (F6Set, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return F6Set{}, err
	}
	zeroPath := filepath.Join(dir, "zero_bytes.db")
	if err := os.WriteFile(zeroPath, nil, 0o644); err != nil {
		return F6Set{}, err
	}
	notSQLitePath := filepath.Join(dir, "not_sqlite.db")
	if err := os.WriteFile(notSQLitePath, []byte("NOT_A_VALID_SQLITE_HEADER_1234567890"), 0o644); err != nil {
		return F6Set{}, err
	}

	emptyDBPath := filepath.Join(dir, "empty_schema.db")
	if err := execSQLBatch(emptyDBPath, []string{
		LatestV0281DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.1"}', '');`,
	}); err != nil {
		return F6Set{}, err
	}
	emptyHash, err := fileSHA256Hex(emptyDBPath)
	if err != nil {
		return F6Set{}, err
	}

	largeDBPath := filepath.Join(dir, "large_payload.db")
	largeContent := "# 超长 Markdown 笔记边界测试\n" + strings.Repeat("这是一段用于验证大字段流式读取与 FTS5 索引无内存溢出的重复段落内容。\n", 10000)
	if err := execSQLBatch(largeDBPath, []string{
		LatestV0281DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.1"}', '');`,
		`INSERT INTO user(id, username, role, password_hash) VALUES (1, 'large_user', 'ADMIN', 'hash');`,
		fmt.Sprintf("INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES (1, 'large-memo-1', 1, '%s', 'PRIVATE', '{}');", strings.ReplaceAll(largeContent, "'", "''")),
	}); err != nil {
		return F6Set{}, err
	}
	largeHash, err := fileSHA256Hex(largeDBPath)
	if err != nil {
		return F6Set{}, err
	}

	return F6Set{
		ZeroBytesDBPath: zeroPath,
		NotSQLiteDBPath: notSQLitePath,
		EmptySchemaDB: FixtureInfo{
			Code:          "F6-empty-schema",
			SchemaVersion: "0.28.1",
			DBPath:        emptyDBPath,
			DBSHA256:      emptyHash,
		},
		LargePayloadDB: FixtureInfo{
			Code:                  "F6-large-payload",
			SchemaVersion:         "0.28.1",
			DBPath:                largeDBPath,
			DBSHA256:              largeHash,
			ExpectedUsers:         1,
			ExpectedTopLevelNotes: 1,
		},
	}, nil
}

// GenerateF7MissingAssets creates F7: LOCAL attachments with missing files, 0-byte size mismatch, Windows/Linux path separators, legacy absolute paths, and path traversal attempts.
func GenerateF7MissingAssets(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "memos_missing_assets.db")
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return FixtureInfo{}, err
	}

	// Create the outside sentinel file to verify path traversal never reads it
	outsideSentinel := filepath.Join(dir, "outside_secret.txt")
	if err := os.WriteFile(outsideSentinel, []byte("TOP_SECRET_OUTSIDE_ASSETS_ROOT"), 0o644); err != nil {
		return FixtureInfo{}, err
	}

	checks := make(map[string]string)
	var err error
	if checks["assets/ok_1.txt"], err = writeAssetFile(dir, "assets/ok_1.txt", []byte("ok_1_content")); err != nil {
		return FixtureInfo{}, err
	}
	if checks["assets/win_slash_2.txt"], err = writeAssetFile(dir, "assets/win_slash_2.txt", []byte("win_slash_2_content")); err != nil {
		return FixtureInfo{}, err
	}
	if checks["assets/linux_abs_3.txt"], err = writeAssetFile(dir, "assets/linux_abs_3.txt", []byte("linux_abs_3_content")); err != nil {
		return FixtureInfo{}, err
	}
	if checks["assets/win_abs_4.txt"], err = writeAssetFile(dir, "assets/win_abs_4.txt", []byte("win_abs_4_content")); err != nil {
		return FixtureInfo{}, err
	}
	// File 7 exists on disk but is 0 bytes while DB says 4096 bytes
	if _, err = writeAssetFile(dir, "assets/zero_size_7.bin", []byte{}); err != nil {
		return FixtureInfo{}, err
	}

	stmts := []string{
		LatestV0281DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.1"}', '');`,
		`INSERT INTO user(id, username, role, password_hash) VALUES (1, 'asset_tester', 'ADMIN', 'hash');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES (101, 'memo-assets-1', 1, 'Memo testing local attachments', 'PRIVATE', '{}');`,
		`INSERT INTO attachment(id, uid, creator_id, filename, type, size, memo_id, storage_type, reference, payload) VALUES
		(1, 'att-ok-1', 1, 'ok_1.txt', 'text/plain', 12, 101, 'LOCAL', 'assets/ok_1.txt', '{}'),
		(2, 'att-win-slash-2', 1, 'win_slash_2.txt', 'text/plain', 19, 101, 'LOCAL', 'assets\win_slash_2.txt', '{}'),
		(3, 'att-linux-abs-3', 1, 'linux_abs_3.txt', 'text/plain', 19, 101, 'LOCAL', '/var/opt/memos/data/assets/linux_abs_3.txt', '{}'),
		(4, 'att-win-abs-4', 1, 'win_abs_4.txt', 'text/plain', 17, 101, 'LOCAL', 'D:\MemosData\assets\win_abs_4.txt', '{}'),
		(5, 'att-missing-5', 1, 'missing_5.png', 'image/png', 8192, 101, 'LOCAL', 'assets/missing_5.png', '{}'),
		(6, 'att-missing-6', 1, 'missing_6.pdf', 'application/pdf', 16384, 101, 'LOCAL', 'assets/missing_6.pdf', '{}'),
		(7, 'att-zero-size-7', 1, 'zero_size_7.bin', 'application/octet-stream', 4096, 101, 'LOCAL', 'assets/zero_size_7.bin', '{}'),
		(8, 'att-traversal-8', 1, 'outside_secret.txt', 'text/plain', 30, 101, 'LOCAL', '../outside_secret.txt', '{}');`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                  "F7-missing-assets",
		SchemaVersion:         "0.28.1",
		DBPath:                dbPath,
		AssetsDir:             assetsDir,
		DBSHA256:              dbHash,
		AssetChecksums:        checks,
		ExpectedUsers:         1,
		ExpectedTopLevelNotes: 1,
		ExpectedAttachments:   7, // 4 ready + 2 missing_blob + 1 zero-byte/mismatch; item 8 is rejected as security traversal
	}, nil
}

// GenerateF8DirtyOrphans creates F8: orphan records caused by _pragma=foreign_keys(0), malformed JSON payload, and a physically corrupted B-tree file.
func GenerateF8DirtyOrphans(dir string) (F8Set, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return F8Set{}, err
	}
	dbPath := filepath.Join(dir, "dirty_orphans.db")
	stmts := []string{
		LatestV0281DDL,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.1"}', '');`,
		`INSERT INTO user(id, username, role, password_hash) VALUES (101, 'clean_owner', 'ADMIN', 'hash');`,
		// 1001: normal valid memo
		// 1002: valid creator, but malformed JSON payload and negative timestamp
		// 1099: orphan creator_id = 99999 (user deleted)
		// 2099: orphan comment memo whose parent memo 66666 was deleted
		`INSERT INTO memo(id, uid, creator_id, created_ts, updated_ts, content, visibility, payload) VALUES
		(1001, 'valid-memo-1001', 101, 1700000000, 1700000000, 'Valid memo content #validtag', 'PRIVATE', '{"tags":["validtag"]}'),
		(1002, 'bad-json-memo-1002', 101, -500, -100, 'Memo with corrupted payload JSON #fallbacktag', 'PRIVATE', '{malformed_json_payload_missing_quote'),
		(1099, 'orphan-creator-memo-1099', 99999, 1700000100, 1700000100, 'Memo whose creator user 99999 was deleted', 'PRIVATE', '{}'),
		(2099, 'orphan-comment-2099', 101, 1700000200, 1700000200, 'Comment whose parent memo 66666 was deleted', 'PRIVATE', '{}');`,
		// Orphan relations: 77777 -> 1001 (missing source), 2099 -> 66666 (comment pointing to deleted parent)
		`INSERT INTO memo_relation(memo_id, related_memo_id, type) VALUES
		(77777, 1001, 'REFERENCE'),
		(2099, 66666, 'COMMENT');`,
		// Orphan attachment: memo_id = 88888 does not exist, must be detached (memo_id = NULL) and preserved!
		`INSERT INTO attachment(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type, payload) VALUES
		(5099, 'orphan-att-5099', 101, 'precious_orphan.txt', X'4F525048414E5F46494C455F44415441', 'text/plain', 16, 88888, 'DATABASE', '{}');`,
		// Orphan reaction & orphan share
		`INSERT INTO reaction(id, creator_id, content_id, reaction_type) VALUES (799, 101, 'memos/non-existent-memo-uid', '👍');`,
		`INSERT INTO memo_share(id, uid, memo_id, creator_id) VALUES (899, 'orphan-share-uid', 55555, 101);`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return F8Set{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return F8Set{}, err
	}

	// Build a physically corrupted SQLite B-tree file by copying dirty_orphans.db and overwriting middle pages with garbage
	corruptedPath := filepath.Join(dir, "corrupted_btree.db")
	rawBytes, err := os.ReadFile(dbPath)
	if err != nil {
		return F8Set{}, err
	}
	// Overwrite bytes from offset 4096 to end with 0xFF to break B-tree page structure while keeping header recognizable
	if len(rawBytes) > 4096 {
		for i := 4096; i < len(rawBytes); i++ {
			rawBytes[i] = 0xFF
		}
	} else {
		for i := 100; i < len(rawBytes); i++ {
			rawBytes[i] = 0xFF
		}
	}
	if err := os.WriteFile(corruptedPath, rawBytes, 0o644); err != nil {
		return F8Set{}, err
	}

	return F8Set{
		DirtyOrphansDB: FixtureInfo{
			Code:                  "F8-dirty-orphans",
			SchemaVersion:         "0.28.1",
			DBPath:                dbPath,
			DBSHA256:              dbHash,
			ExpectedUsers:         1,
			ExpectedTopLevelNotes: 3, // 1001, 1002 (bad json recovered), 1099 (re-assigned to admin); 2099 is quarantined orphan comment
			ExpectedAttachments:   1, // 5099 preserved as unlinked attachment
			ExpectedOrphanItems:   4, // orphan comment 2099, orphan relation 77777->1001, orphan reaction 799, orphan share 899
		},
		CorruptedBTreeDB: corruptedPath,
	}, nil
}

// GenerateF9CustomExtended creates F9: user/Claude modified schema with unknown columns, unknown tables, legacy migration_history, and unknown JSON keys.
func GenerateF9CustomExtended(dir string) (FixtureInfo, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return FixtureInfo{}, err
	}
	dbPath := filepath.Join(dir, "custom_extended.db")
	stmts := []string{
		LatestV0281DDL,
		// Legacy migration_history table left over from pre-0.22 upgrades
		`CREATE TABLE migration_history (
		  version TEXT NOT NULL PRIMARY KEY,
		  created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now'))
		);`,
		`INSERT INTO migration_history(version, created_ts) VALUES ('0.21.0', 1690000000);`,
		// User/Claude custom added columns on memo table
		`ALTER TABLE memo ADD COLUMN custom_mood TEXT NOT NULL DEFAULT 'calm';`,
		`ALTER TABLE memo ADD COLUMN custom_word_count INTEGER NOT NULL DEFAULT 0;`,
		// User/Claude custom standalone table
		`CREATE TABLE custom_ai_summaries (
		  id INTEGER PRIMARY KEY AUTOINCREMENT,
		  memo_uid TEXT NOT NULL,
		  summary_text TEXT NOT NULL,
		  model_name TEXT NOT NULL
		);`,
		`INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{"schemaVersion":"0.28.1"}', '');`,
		`INSERT INTO user(id, username, role, password_hash) VALUES (101, 'custom_owner', 'ADMIN', 'hash');`,
		`INSERT INTO user_setting(user_id, key, value) VALUES (101, 'CUSTOM_PLUGIN_CONFIG', '{"enableDailyQuote":true,"accent":"amber"}');`,
		`INSERT INTO memo(id, uid, creator_id, content, visibility, payload, custom_mood, custom_word_count) VALUES
		(1001, 'ext-memo-1', 101, 'Memo with custom columns and unknown JSON keys', 'PRIVATE', '{"tags":["custom"],"claudeCustomDigest":"Key takeaway 1","weatherInfo":{"city":"Hangzhou","tempC":22}}', 'inspired', 128),
		(1002, 'ext-memo-2', 101, 'Second memo with custom columns', 'PUBLIC', '{"tags":["custom"],"extraFlag":true}', 'focused', 64);`,
		`INSERT INTO custom_ai_summaries(id, memo_uid, summary_text, model_name) VALUES
		(1, 'ext-memo-1', 'Summary of first memo', 'claude-3-7-sonnet'),
		(2, 'ext-memo-2', 'Summary of second memo', 'claude-3-7-sonnet');`,
	}
	if err := execSQLBatch(dbPath, stmts); err != nil {
		return FixtureInfo{}, err
	}
	dbHash, err := fileSHA256Hex(dbPath)
	if err != nil {
		return FixtureInfo{}, err
	}
	return FixtureInfo{
		Code:                    "F9-custom-extended",
		SchemaVersion:           "0.28.1",
		DBPath:                  dbPath,
		DBSHA256:                dbHash,
		ExpectedUsers:           1,
		ExpectedTopLevelNotes:   2,
		ExpectedUnknownExtItems: 6, // migration_history, custom_ai_summaries (2 rows), custom_mood/custom_word_count, unknown JSON keys, CUSTOM_PLUGIN_CONFIG
	}, nil
}

// GenerateF10WALUncheckpointed creates F10: an active WAL-mode database with uncheckpointed transactions in .db-wal
// (using a special filename containing spaces, '#', '%', parentheses, and CJK characters) plus a missing-WAL sidecar specimen.
func GenerateF10WALUncheckpointed(dir string) (F10Set, error) {
	if err := assertSafeTargetDir(dir); err != nil {
		return F10Set{}, err
	}
	withWALDir := filepath.Join(dir, "with_wal")
	missingWALDir := filepath.Join(dir, "missing_wal")
	stagingDir := filepath.Join(dir, "_staging_capture")
	for _, d := range []string{withWALDir, missingWALDir, stagingDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return F10Set{}, err
		}
	}
	defer os.RemoveAll(stagingDir)

	stageDB := filepath.Join(stagingDir, "stage.db")
	targetDB := filepath.Join(withWALDir, "my memos 默栖 #backup%25 (2026).db")
	targetWAL := targetDB + "-wal"
	targetSHM := targetDB + "-shm"
	missingWALDB := filepath.Join(missingWALDir, "memos_missing_wal.db")

	// We use Python's built-in sqlite3 to deterministically hold the WAL connection open with wal_autocheckpoint=0,
	// commit 5 new memos + 2 attachments into stage.db-wal without checkpointing, and copy the triplet while open.
	payload, err := json.Marshal(struct {
		DDL          string `json:"ddl"`
		StageDB      string `json:"stage_db"`
		TargetDB     string `json:"target_db"`
		TargetWAL    string `json:"target_wal"`
		TargetSHM    string `json:"target_shm"`
		MissingWALDB string `json:"missing_wal_db"`
	}{
		DDL:          LatestV0281DDL,
		StageDB:      stageDB,
		TargetDB:     targetDB,
		TargetWAL:    targetWAL,
		TargetSHM:    targetSHM,
		MissingWALDB: missingWALDB,
	})
	if err != nil {
		return F10Set{}, err
	}

	pyScript := `
import json, os, shutil, sqlite3, sys

cfg = json.loads(sys.stdin.read())
conn = sqlite3.connect(cfg["stage_db"], isolation_level=None)
try:
    conn.execute("PRAGMA journal_mode = WAL;")
    conn.execute("PRAGMA synchronous = FULL;")
    conn.execute("PRAGMA wal_autocheckpoint = 0;")
    conn.executescript(cfg["ddl"])
    conn.execute("BEGIN;")
    conn.execute("INSERT INTO system_setting(name, value, description) VALUES ('BASIC', '{\"schemaVersion\":\"0.28.1\"}', '');")
    conn.execute("INSERT INTO user(id, username, role, password_hash) VALUES (101, 'wal_user', 'ADMIN', 'hash');")
    for i in range(1, 11):
        conn.execute(
            "INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES (?, ?, 101, ?, 'PRIVATE', '{}');",
            (1000 + i, f"checkpointed-memo-{i}", f"Checkpointed memo #{i} in main .db file"),
        )
    conn.execute("COMMIT;")
    # Checkpoint the first 10 memos into the main .db file
    conn.execute("PRAGMA wal_checkpoint(TRUNCATE);")

    # Now write 5 new memos and 2 attachments ONLY into the WAL file (with wal_autocheckpoint = 0)
    conn.execute("BEGIN;")
    for i in range(1, 6):
        conn.execute(
            "INSERT INTO memo(id, uid, creator_id, content, visibility, payload) VALUES (?, ?, 101, ?, 'PRIVATE', '{\"tags\":[\"wal_only\"]}');",
            (2000 + i, f"uncheckpointed-wal-memo-{i}", f"Uncheckpointed WAL-only memo #{i} that lives in .db-wal"),
        )
    conn.execute("INSERT INTO attachment(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type) VALUES (501, 'wal-att-1', 101, 'wal1.txt', X'57414C31', 'text/plain', 4, 2001, 'DATABASE');")
    conn.execute("INSERT INTO attachment(id, uid, creator_id, filename, blob, type, size, memo_id, storage_type) VALUES (502, 'wal-att-2', 101, 'wal2.txt', X'57414C32', 'text/plain', 4, 2002, 'DATABASE');")
    conn.execute("COMMIT;")

    # Copy triplet while connection is open so SQLite does not auto-checkpoint and unlink -wal/-shm on close
    shutil.copy2(cfg["stage_db"], cfg["target_db"])
    shutil.copy2(cfg["stage_db"] + "-wal", cfg["target_wal"])
    if os.path.exists(cfg["stage_db"] + "-shm"):
        shutil.copy2(cfg["stage_db"] + "-shm", cfg["target_shm"])
    # Also copy ONLY the main .db file (whose header bytes 18..19 are 0x02 WAL mode) without -wal for the missing-WAL warning test
    shutil.copy2(cfg["stage_db"], cfg["missing_wal_db"])
finally:
    conn.close()
`
	cmd := exec.Command("python", "-c", pyScript)
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return F10Set{}, fmt.Errorf("F10 WAL generation failed (%v): %s", err, string(out))
	}

	dbHash, err := fileSHA256Hex(targetDB)
	if err != nil {
		return F10Set{}, err
	}
	walHash, err := fileSHA256Hex(targetWAL)
	if err != nil {
		return F10Set{}, err
	}

	return F10Set{
		UncheckpointedTriplet: FixtureInfo{
			Code:                  "F10-wal-uncheckpointed",
			SchemaVersion:         "0.28.1",
			DBPath:                targetDB,
			WALPath:               targetWAL,
			SHMPath:               targetSHM,
			DBSHA256:              dbHash,
			WALSHA256:             walHash,
			ExpectedUsers:         1,
			ExpectedTopLevelNotes: 15, // 10 in .db + 5 in .db-wal
			ExpectedAttachments:   2,  // 2 in .db-wal
		},
		MissingWALSidecarDB: missingWALDB,
	}, nil
}
