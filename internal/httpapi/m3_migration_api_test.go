package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlcipher "github.com/mutecomm/go-sqlcipher/v4"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func createSyntheticLegacyMymemosDB(t *testing.T, dir string) (string, []byte, string) {
	t.Helper()
	dbPath := filepath.Join(dir, "legacy_mymemos.db")
	// Open plaintext SQLite 3 database without PRAGMA key.
	conn, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		// Ensure sqlite3 driver is referenced from go-sqlcipher.
		_ = sqlcipher.SQLiteDriver{}
		t.Fatalf("open legacy sqlite: %v", err)
	}
	ddl := `
		PRAGMA journal_mode = DELETE;
		CREATE TABLE migration_history (version TEXT PRIMARY KEY, created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')));
		INSERT INTO migration_history (version) VALUES ('0.28.1');
		CREATE TABLE user (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			updated_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			row_status TEXT NOT NULL DEFAULT 'NORMAL',
			username TEXT NOT NULL UNIQUE,
			role TEXT NOT NULL DEFAULT 'USER',
			email TEXT NOT NULL DEFAULT '',
			nickname TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL DEFAULT '',
			avatar_url TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO user (id, username, role, nickname, password_hash) VALUES (1, 'legacy_owner', 'HOST', 'Legacy Owner', '$2a$10$legacybcrypt');
		CREATE TABLE memo (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			creator_id INTEGER NOT NULL,
			created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			updated_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			row_status TEXT NOT NULL DEFAULT 'NORMAL',
			content TEXT NOT NULL DEFAULT '',
			visibility TEXT NOT NULL DEFAULT 'PRIVATE',
			pinned INTEGER NOT NULL DEFAULT 0,
			payload TEXT NOT NULL DEFAULT '{}',
			custom_extra_col TEXT DEFAULT 'preserved_value'
		);
		INSERT INTO memo (id, uid, creator_id, content, visibility, pinned) VALUES
			(1, 'memo-u1', 1, '# Legacy Note One\nMigrated content #imported', 'PRIVATE', 1),
			(2, 'memo-u2', 1, 'Legacy comment body', 'PRIVATE', 0);
		CREATE TABLE memo_relation (
			memo_id INTEGER NOT NULL,
			related_memo_id INTEGER NOT NULL,
			type TEXT NOT NULL,
			PRIMARY KEY (memo_id, related_memo_id, type)
		);
		INSERT INTO memo_relation (memo_id, related_memo_id, type) VALUES (2, 1, 'COMMENT');
		CREATE TABLE attachment (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			creator_id INTEGER NOT NULL,
			created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			updated_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			filename TEXT NOT NULL DEFAULT '',
			blob BLOB DEFAULT NULL,
			type TEXT NOT NULL DEFAULT 'text/plain',
			size INTEGER NOT NULL DEFAULT 0,
			memo_id INTEGER DEFAULT NULL,
			storage_type TEXT NOT NULL DEFAULT 'DATABASE',
			reference TEXT NOT NULL DEFAULT '',
			payload TEXT NOT NULL DEFAULT '{}'
		);
		INSERT INTO attachment (id, uid, creator_id, filename, blob, type, size, memo_id, storage_type)
		VALUES (1, 'att-u1', 1, 'hello_legacy.txt', CAST('LEGACY_BLOB_PAYLOAD_2026' AS BLOB), 'text/plain', 24, 1, 'DATABASE');
		CREATE TABLE memo_share (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			memo_id INTEGER NOT NULL,
			creator_id INTEGER NOT NULL,
			created_ts BIGINT NOT NULL DEFAULT (strftime('%s', 'now')),
			expires_ts BIGINT DEFAULT NULL
		);
		INSERT INTO memo_share (id, uid, memo_id, creator_id) VALUES (1, 'legacy-share-tok', 1, 1);
	`
	if _, err := conn.Exec(ddl); err != nil {
		_ = conn.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read legacy db: %v", err)
	}
	sum := sha256.Sum256(raw)
	return dbPath, raw, hex.EncodeToString(sum[:])
}

func TestM3MigrationHTTP5StepFlowRBACAndAttachmentBridge(t *testing.T) {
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
	cfg := &config.Config{DataDir: filepath.Join(tmp, "data"), DBPath: dbPath, ManifestPath: manifestPath, DefaultTZ: "Asia/Shanghai"}
	fc := auth.NewFakeClock(time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	setupToken, _ := authSvc.EnsureBootstrapRow(ctx, "")
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	notesSvc := notes.NewService(store, authSvc, syncSvc, fc)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, fc)
	if err != nil {
		t.Fatal(err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, fc)
	migSvc := migration.NewService(store, &keys, syncSvc.Hub(), cfg.DataDir, filepath.Join(cfg.DataDir, "attachments", "blobs"), fc.Now)
	if err := migSvc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		migSvc.Wait()
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	}()

	srv := NewServerWithServices(cfg, authSvc, Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
		Migration:   migSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	// Bootstrap admin + create normal user + create admin PAT.
	initRec := doJSONReq(srv, "POST", "/api/v1/bootstrap/init", map[string]any{
		"setupToken": setupToken, "username": "owner", "password": "OwnerStrong#2026!", "instanceTimezone": "Asia/Shanghai",
	}, nil, nil)
	if initRec.Code != http.StatusCreated {
		t.Fatalf("bootstrap init %d: %s", initRec.Code, initRec.Body.String())
	}
	var initEnv struct {
		Data struct {
			User        struct{ ID string `json:"id"` } `json:"user"`
			AccessToken string                          `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initEnv)
	adminHdr := map[string]string{"Authorization": "Bearer " + initEnv.Data.AccessToken}

	// Admin PAT MUST be rejected (403 FORBIDDEN) on migration endpoints!
	pat, err := authSvc.CreatePAT(ctx, initEnv.Data.User.ID, "admin-pat", nil)
	if err != nil {
		t.Fatal(err)
	}
	patRec := doJSONReq(srv, "GET", "/api/v1/admin/migrations/jobs", nil, map[string]string{"Authorization": "Bearer " + pat.Token}, nil)
	if patRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for PAT on migration endpoint, got %d", patRec.Code)
	}

	// Normal USER MUST be rejected (403 FORBIDDEN)!
	if _, err := authSvc.CreateUser(ctx, "member01", "Member", "", "USER", "MemberStrong#2026!"); err != nil {
		t.Fatal(err)
	}
	userLogin := doJSONReq(srv, "POST", "/api/v1/auth/login", map[string]any{"username": "member01", "password": "MemberStrong#2026!"}, nil, nil)
	var userEnv struct {
		Data struct{ AccessToken string `json:"accessToken"` } `json:"data"`
	}
	_ = json.Unmarshal(userLogin.Body.Bytes(), &userEnv)
	userRec := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs", map[string]any{"sourceType": "upload"}, map[string]string{"Authorization": "Bearer " + userEnv.Data.AccessToken}, nil)
	if userRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin user on migration endpoint, got %d", userRec.Code)
	}

	// Create synthetic legacy mymemos DB in isolated directory.
	legacyDir := t.TempDir()
	legacyPath, legacyBytes, legacySHA := createSyntheticLegacyMymemosDB(t, legacyDir)

	// === Flow A: Frontend 5-step chunked upload flow ===
	createRec := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs", map[string]any{"sourceType": "upload"}, adminHdr, nil)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create migration job %d: %s", createRec.Code, createRec.Body.String())
	}
	if createRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("missing Cache-Control: private, no-store")
	}
	var jobEnv struct {
		Data struct {
			JobID      string `json:"jobId"`
			SourceType string `json:"sourceType"`
		} `json:"data"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &jobEnv)
	jobID := jobEnv.Data.JobID
	if jobID == "" || jobEnv.Data.SourceType != "upload" {
		t.Fatalf("unexpected created job: %s", createRec.Body.String())
	}

	// Init upload -> upload part 1 -> complete upload.
	upInit := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+jobID+"/uploads", map[string]any{
		"fileKind":  "db",
		"filename":  "legacy_mymemos.db",
		"totalSize": len(legacyBytes),
		"sha256":    legacySHA,
	}, adminHdr, nil)
	if upInit.Code != http.StatusCreated {
		t.Fatalf("init upload %d: %s", upInit.Code, upInit.Body.String())
	}
	var upEnv struct {
		Data struct{ UploadID string `json:"uploadId"` } `json:"data"`
	}
	_ = json.Unmarshal(upInit.Body.Bytes(), &upEnv)

	partReq := httptest.NewRequest("PUT", "http://127.0.0.1:8080/api/v1/admin/migrations/jobs/"+jobID+"/uploads/"+upEnv.Data.UploadID+"/parts/1", bytes.NewReader(legacyBytes))
	partReq.Header.Set("Authorization", "Bearer "+initEnv.Data.AccessToken)
	partReq.Header.Set("X-Chunk-SHA256", legacySHA)
	partRec := httptest.NewRecorder()
	srv.ServeHTTP(partRec, partReq)
	if partRec.Code != http.StatusOK {
		t.Fatalf("upload part %d: %s", partRec.Code, partRec.Body.String())
	}

	compRec := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+jobID+"/uploads/"+upEnv.Data.UploadID+"/complete", map[string]any{"sha256": legacySHA}, adminHdr, nil)
	if compRec.Code != http.StatusOK {
		t.Fatalf("complete upload %d: %s", compRec.Code, compRec.Body.String())
	}

	// Preflight dry-run.
	preRec := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+jobID+"/preflight", map[string]any{}, adminHdr, nil)
	if preRec.Code != http.StatusOK {
		t.Fatalf("preflight %d: %s", preRec.Code, preRec.Body.String())
	}
	var preEnv struct {
		Data struct {
			DetectedProduct       string `json:"detectedProduct"`
			DetectedSchemaVersion string `json:"detectedSchemaVersion"`
			LegacyUsers           []struct {
				LegacyUserID string `json:"legacyUserId"`
				Username     string `json:"username"`
			} `json:"legacyUsers"`
			UnknownColumns []struct {
				TableName  string `json:"tableName"`
				ColumnName string `json:"columnName"`
			} `json:"unknownColumns"`
		} `json:"data"`
	}
	_ = json.Unmarshal(preRec.Body.Bytes(), &preEnv)
	if preEnv.Data.DetectedProduct != "mymemos" || preEnv.Data.DetectedSchemaVersion == "" ||
		len(preEnv.Data.LegacyUsers) != 1 || preEnv.Data.LegacyUsers[0].LegacyUserID != "1" {
		t.Fatalf("unexpected preflight payload: %s", preRec.Body.String())
	}

	// Execute with frontend string legacyUserId="1" -> 202 Accepted!
	execRec := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+jobID+"/execute", map[string]any{
		"acknowledgeWalWarning": false,
		"duplicatePolicy":       "skip_existing",
		"sharePolicy":           "disable_all",
		"userMappings": []map[string]any{
			{"legacyUserId": "1", "targetMode": "merge_to_admin", "targetUserId": initEnv.Data.User.ID},
		},
	}, adminHdr, nil)
	if execRec.Code != http.StatusAccepted {
		t.Fatalf("execute %d: %s", execRec.Code, execRec.Body.String())
	}

	// Wait for background worker completion and verify SSE terminal event + JSON/Markdown reports.
	migSvc.Wait()

	sseRec := doJSONReq(srv, "GET", "/api/v1/admin/migrations/jobs/"+jobID+"/events", nil, adminHdr, nil)
	if sseRec.Code != http.StatusOK || !strings.Contains(sseRec.Body.String(), `"status":"completed"`) {
		t.Fatalf("expected SSE terminal completed event, got %d: %s", sseRec.Code, sseRec.Body.String())
	}

	repJSON := doJSONReq(srv, "GET", "/api/v1/admin/migrations/jobs/"+jobID+"/report?format=json", nil, adminHdr, nil)
	if repJSON.Code != http.StatusOK || !strings.Contains(repJSON.Body.String(), `"status":"completed"`) {
		t.Fatalf("report json %d: %s", repJSON.Code, repJSON.Body.String())
	}
	repMD := doJSONReq(srv, "GET", "/api/v1/admin/migrations/jobs/"+jobID+"/report?format=markdown", nil, adminHdr, nil)
	if repMD.Code != http.StatusOK || !strings.Contains(repMD.Body.String(), "# Migration report") {
		t.Fatalf("report markdown %d: %s", repMD.Code, repMD.Body.String())
	}

	// Verify migrated note AND migrated attachment are directly readable through M2 APIs!
	notesRec := doJSONReq(srv, "GET", "/api/v1/notes", nil, adminHdr, nil)
	if notesRec.Code != http.StatusOK || !strings.Contains(notesRec.Body.String(), "Legacy Note One") {
		t.Fatalf("migrated note not visible via /api/v1/notes: %d %s", notesRec.Code, notesRec.Body.String())
	}
	attsRec := doJSONReq(srv, "GET", "/api/v1/attachments", nil, adminHdr, nil)
	var attsEnv struct {
		Data struct {
			Items []struct{ ID string `json:"id"` } `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(attsRec.Body.Bytes(), &attsEnv)
	if len(attsEnv.Data.Items) != 1 {
		t.Fatalf("expected 1 migrated attachment, got %s", attsRec.Body.String())
	}
	contentRec := doJSONReq(srv, "GET", "/api/v1/attachments/"+attsEnv.Data.Items[0].ID+"/content", nil, adminHdr, nil)
	if contentRec.Code != http.StatusOK || contentRec.Body.String() != "LEGACY_BLOB_PAYLOAD_2026" {
		t.Fatalf("migrated attachment content bridge failed: code=%d body=%q", contentRec.Code, contentRec.Body.String())
	}

	// Staging cleanup succeeds.
	cleanRec := doJSONReq(srv, "DELETE", "/api/v1/admin/migrations/jobs/"+jobID+"/staging", nil, adminHdr, nil)
	if cleanRec.Code != http.StatusOK {
		t.Fatalf("staging cleanup %d: %s", cleanRec.Code, cleanRec.Body.String())
	}

	// === Flow B: server_path mode + direct /chunks endpoint + read-only source verification ===
	spCreate := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs", map[string]any{"sourceType": "server_path"}, adminHdr, nil)
	if spCreate.Code != http.StatusCreated {
		t.Fatalf("create server_path job %d: %s", spCreate.Code, spCreate.Body.String())
	}
	var spEnv struct {
		Data struct{ JobID string `json:"jobId"` } `json:"data"`
	}
	_ = json.Unmarshal(spCreate.Body.Bytes(), &spEnv)

	spSet := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+spEnv.Data.JobID+"/source-path", map[string]any{
		"dbPath": legacyPath,
	}, adminHdr, nil)
	if spSet.Code != http.StatusOK {
		t.Fatalf("set source-path %d: %s", spSet.Code, spSet.Body.String())
	}
	spPre := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+spEnv.Data.JobID+"/preflight", map[string]any{}, adminHdr, nil)
	if spPre.Code != http.StatusOK || !strings.Contains(spPre.Body.String(), `"duplicateHits":{"attachments":0,"notes":`) {
		t.Fatalf("server_path preflight %d: %s", spPre.Code, spPre.Body.String())
	}
	// Confirm original legacy DB file SHA-256 is byte-for-byte untouched!
	afterBytes, _ := os.ReadFile(legacyPath)
	afterSum := sha256.Sum256(afterBytes)
	if hex.EncodeToString(afterSum[:]) != legacySHA {
		t.Fatal("CRITICAL: server_path preflight mutated source legacy DB!")
	}

	// Direct PUT /chunks endpoint check on a third upload job.
	chCreate := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs", map[string]any{"sourceType": "upload"}, adminHdr, nil)
	var chJob struct {
		Data struct{ JobID string `json:"jobId"` } `json:"data"`
	}
	_ = json.Unmarshal(chCreate.Body.Bytes(), &chJob)
	chReq := httptest.NewRequest("PUT", "http://127.0.0.1:8080/api/v1/admin/migrations/jobs/"+chJob.Data.JobID+"/chunks?file_kind=db&chunk_index=0&total_chunks=1", bytes.NewReader(legacyBytes))
	chReq.Header.Set("Authorization", "Bearer "+initEnv.Data.AccessToken)
	chReq.Header.Set("X-Chunk-SHA256", legacySHA)
	chRec := httptest.NewRecorder()
	srv.ServeHTTP(chRec, chReq)
	if chRec.Code != http.StatusOK {
		t.Fatalf("PUT /chunks %d: %s", chRec.Code, chRec.Body.String())
	}
	chPre := doJSONReq(srv, "POST", "/api/v1/admin/migrations/jobs/"+chJob.Data.JobID+"/preflight", map[string]any{}, adminHdr, nil)
	if chPre.Code != http.StatusOK {
		t.Fatalf("preflight after PUT /chunks %d: %s", chPre.Code, chPre.Body.String())
	}
}
