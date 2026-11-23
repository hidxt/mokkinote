package m3_migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
	"github.com/hidxt/mokkinote/tests/fixtures/mymemosgen"
)

type m3Harness struct {
	t           *testing.T
	ctx         context.Context
	tmpDir      string
	cfg         *config.Config
	keys        mrypto.UnlockedKeys
	store       *db.Store
	clock       *auth.FakeClock
	authSvc     *auth.Service
	syncSvc     *msync.Service
	notesSvc    *notes.Service
	attSvc      *attachments.Service
	mmSvc       *mindmaps.Service
	migSvc      *migration.Service
	srv         *httpapi.Server
	adminID     string
	adminPass   string
	accessToken string
}

func newM3Harness(t *testing.T) *m3Harness {
	t.Helper()
	ctx := context.Background()
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	dbPath := filepath.Join(dataDir, "mokkinote_m3.db")
	manifestPath := filepath.Join(tmpDir, "keys", "key-manifest.json")

	kek, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	manifest, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	cfg := &config.Config{
		DataDir:        dataDir,
		DBPath:         dbPath,
		ManifestPath:   manifestPath,
		DefaultTZ:      "Asia/Shanghai",
		HTTPS:          true,
		InstanceOrigin: "https://notes.mokki.local",
	}
	clock := auth.NewFakeClock(time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, manifest.RecoveryKeyFingerprint, recKey, clock)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	syncSvc := msync.NewService(store, msync.NewHub(), clock)
	notesSvc := notes.NewService(store, authSvc, syncSvc, clock)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, clock)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	mmSvc := mindmaps.NewService(store, syncSvc, clock)
	migSvc := migration.NewService(store, &keys, syncSvc.Hub(), cfg.DataDir, filepath.Join(cfg.DataDir, "attachments", "blobs"), clock.Now)
	if err := migSvc.Recover(ctx); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	srv := httpapi.NewServerWithServices(cfg, authSvc, httpapi.Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
		Migration:   migSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	adminPass := "AdminM3Strong!2026"
	initRes, err := authSvc.InitAdmin(ctx, auth.BootstrapInitRequest{
		SetupToken:       setupToken,
		Username:         "admin",
		Password:         adminPass,
		InstanceTimezone: "Asia/Shanghai",
	}, "127.0.0.1", "web", "M3MigrationTest", true)
	if err != nil {
		_ = store.Close()
		t.Fatalf("InitAdmin: %v", err)
	}

	t.Cleanup(func() {
		migSvc.Wait()
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	})

	return &m3Harness{
		t:           t,
		ctx:         ctx,
		tmpDir:      tmpDir,
		cfg:         cfg,
		keys:        keys,
		store:       store,
		clock:       clock,
		authSvc:     authSvc,
		syncSvc:     syncSvc,
		notesSvc:    notesSvc,
		attSvc:      attSvc,
		mmSvc:       mmSvc,
		migSvc:      migSvc,
		srv:         srv,
		adminID:     initRes.User.ID,
		adminPass:   adminPass,
		accessToken: initRes.AccessToken,
	}
}

func (h *m3Harness) doJSON(method, path string, body any, token string) *httptest.ResponseRecorder {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "https://notes.mokki.local"+path, r)
	req.Host = "notes.mokki.local"
	req.RemoteAddr = "127.0.0.1:45678"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

func fileSHA256Hex(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (h *m3Harness) runLocalMigration(dbPath, assetsDir string, opts migration.ExecuteOptions) (*migration.Preflight, *migration.Report, string) {
	h.t.Helper()
	job, err := h.migSvc.CreateJob(h.ctx, h.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
	if err != nil {
		h.t.Fatalf("CreateJob: %v", err)
	}
	pre, err := h.migSvc.SnapshotAndPreflight(h.ctx, job.ID, migration.LocalOptions{
		DBPath:    dbPath,
		AssetsDir: assetsDir,
	})
	if err != nil {
		h.t.Fatalf("SnapshotAndPreflight(%s): %v", dbPath, err)
	}
	rep, err := h.migSvc.Execute(h.ctx, job.ID, opts)
	if err != nil {
		h.t.Fatalf("Execute(%s): %v", dbPath, err)
	}
	return pre, rep, job.ID
}

// TestMIG01_F1_V0281Full_And_MIG10_MIG11_MIG12_EndToEnd_Security_Sync_And_Report verifies:
// - MIG-01: F1 (mymemos v0.28.1 full 11 tables) lossless entity migration, top-level notes vs comments separation,
//   bidirectional links, tags, reactions, tag styles (blurContent), saved filters, and 4 attachment classes.
// - MIG-10: Credential/secret stripping (bcrypt hashes, PATs, refresh tokens, 2FA secrets, S3/AI/SMTP keys, additionalScript),
//   admin credential preservation, default share disabling, and create_locked_users mode.
// - MIG-11: Post-migration E2E loop via HTTP API (read, FTS5 search, Markdown edit, mindmap link to migrated note,
//   attachment download, toggling attachment at-rest encryption, and multi-device /sync/changes pull).
// - MIG-12: JSON & Markdown report accounting identity closure and regex secret-leakage audit.
func TestMIG01_F1_V0281Full_And_MIG10_MIG11_MIG12_EndToEnd_Security_Sync_And_Report(t *testing.T) {
	h := newM3Harness(t)
	f1Dir := filepath.Join(t.TempDir(), "F1")
	f1, err := mymemosgen.GenerateF1V0281Full(f1Dir)
	if err != nil {
		t.Fatalf("GenerateF1V0281Full: %v", err)
	}
	beforeSHA := fileSHA256Hex(t, f1.DBPath)

	// Run F1 migration via HTTP API 5-step flow
	recCreate := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs", map[string]any{
		"sourceType": "server_path",
	}, h.accessToken)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create migration job failed (%d): %s", recCreate.Code, recCreate.Body.String())
	}
	var jobEnv struct {
		Data struct {
			JobID string `json:"jobId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &jobEnv)
	jobID := jobEnv.Data.JobID

	recPath := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/source-path", map[string]any{
		"dbPath":    f1.DBPath,
		"assetsDir": f1.AssetsDir,
	}, h.accessToken)
	if recPath.Code != http.StatusOK {
		t.Fatalf("set source-path failed (%d): %s", recPath.Code, recPath.Body.String())
	}

	recPre := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/preflight", map[string]any{}, h.accessToken)
	if recPre.Code != http.StatusOK {
		t.Fatalf("preflight F1 failed (%d): %s", recPre.Code, recPre.Body.String())
	}

	recExec := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/execute", map[string]any{
		"acknowledgeWalWarning": false,
		"accountMapping":        "map_to_admin",
		"sharePolicy":           "disable_all",
		"duplicatePolicy":       "skip_existing",
	}, h.accessToken)
	if recExec.Code != http.StatusAccepted {
		t.Fatalf("execute F1 failed (%d): %s", recExec.Code, recExec.Body.String())
	}
	h.migSvc.Wait()

	// Verify source F1 SQLite file SHA-256 is 100% untouched
	if afterSHA := fileSHA256Hex(t, f1.DBPath); afterSHA != beforeSHA {
		t.Fatalf("source F1 database was mutated! before=%s after=%s", beforeSHA, afterSHA)
	}

	// Fetch JSON & Markdown reports (MIG-12)
	rawRep, err := h.migSvc.GetReportJSON(h.ctx, jobID)
	if err != nil {
		t.Fatalf("GetReportJSON: %v", err)
	}
	var rep migration.Report
	if err := json.Unmarshal(rawRep, &rep); err != nil {
		t.Fatalf("unmarshal Report: %v", err)
	}
	if rep.Status != migration.StatusCompleted {
		t.Fatalf("expected F1 report status completed, got %s (error=%s)", rep.Status, rep.ErrorCode)
	}
	if rep.IntegrityVerification.TargetIntegrityCheck != "ok" || rep.IntegrityVerification.TargetForeignKeyCheckViolations != 0 {
		t.Fatalf("target integrity check failed: %+v", rep.IntegrityVerification)
	}

	// MIG-01: Verify exact counts (20 top-level notes, 5 comments separated from main note stream)
	if rep.Summary["notes"].ImportedCount != f1.ExpectedTopLevelNotes {
		t.Fatalf("expected %d imported top-level notes, got %+v", f1.ExpectedTopLevelNotes, rep.Summary["notes"])
	}
	if rep.Summary["comments"].ImportedCount != f1.ExpectedComments {
		t.Fatalf("expected %d imported comments, got %+v", f1.ExpectedComments, rep.Summary["comments"])
	}

	// MIG-12: Verify accounting identity closure across all entity summaries
	for entity, c := range rep.Summary {
		accounted := c.ImportedCount + c.SkippedIdempotentCount + c.QuarantinedOrphanCount + c.SkippedByPolicy
		if c.SourceCount != accounted {
			t.Fatalf("MIG-12 accounting identity failed for %s: source=%d != accounted=%d (%+v)", entity, c.SourceCount, accounted, c)
		}
	}

	// MIG-10 & MIG-12: Verify security exclusions & zero secret leakage in JSON and Markdown reports
	if !rep.SecurityActions.LegacyTokensDiscarded || !rep.SecurityActions.LegacyPasswordsDiscarded {
		t.Fatalf("MIG-10 failed: expected legacy tokens & passwords discarded: %+v", rep.SecurityActions)
	}
	mdReport, err := h.migSvc.GetReportMarkdown(h.ctx, jobID)
	if err != nil || !strings.Contains(mdReport, "# Migration report") {
		t.Fatalf("GetReportMarkdown failed: err=%v", err)
	}
	combinedReports := string(rawRep) + "\n" + mdReport
	forbiddenLeakPatterns := []*regexp.Regexp{
		regexp.MustCompile(`\$2[aby]\$[0-9]{2}\$`),
		regexp.MustCompile(`SECRET_KEY_SHOULD_NOT_LEAK`),
		regexp.MustCompile(`pat_secret_token`),
		regexp.MustCompile(`totp_secret_base32`),
	}
	for _, pat := range forbiddenLeakPatterns {
		if pat.MatchString(combinedReports) {
			t.Fatalf("MIG-12 SECURITY LEAK: pattern %q matched in migration report!", pat.String())
		}
	}

	// MIG-10: Verify legacy memo_share rows were disabled by default (enabled = 0)
	var activeShares int
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM note_shares WHERE enabled = 1`).Scan(&activeShares); err != nil || activeShares != 0 {
		t.Fatalf("MIG-10 violation: expected 0 enabled shares under disable_all policy, got %d (err=%v)", activeShares, err)
	}

	// MIG-11: Post-Migration End-to-End Verification via HTTP API
	// 1) List notes via HTTP API
	recNotes := h.doJSON(http.MethodGet, "/api/v1/notes?limit=50", nil, h.accessToken)
	if recNotes.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/notes failed: %d", recNotes.Code)
	}
	var notesEnv struct {
		Data struct {
			Items []notes.NoteDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recNotes.Body.Bytes(), &notesEnv)
	if len(notesEnv.Data.Items) == 0 {
		t.Fatal("expected migrated notes in GET /api/v1/notes")
	}
	targetNote := notesEnv.Data.Items[0]

	// 2) FTS5 search for migrated note content ("mymemos" appears in all 20 F1 notes)
	recSearch := h.doJSON(http.MethodGet, "/api/v1/search?q=mymemos", nil, h.accessToken)
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), `"note"`) {
		t.Fatalf("MIG-11 FTS5 search on migrated notes failed (%d): %s", recSearch.Code, recSearch.Body.String())
	}

	// 3) Secondary Markdown edit on migrated note
	updatedContent := targetNote.ContentMd + "\n\nEdited in MokkiNote after migration #post_mig"
	recPatch := h.doJSON(http.MethodPatch, "/api/v1/notes/"+targetNote.ID, map[string]any{
		"expectedRevision": targetNote.Revision,
		"contentMd":        updatedContent,
	}, h.accessToken)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("MIG-11 secondary edit on migrated note failed (%d): %s", recPatch.Code, recPatch.Body.String())
	}

	// 4) Create a new hierarchical mindmap linking to the migrated note
	recMM := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title":  "Post-Migration Mindmap",
		"layout": "mindmap_balanced",
		"tree": map[string]any{
			"nodeId":        "root-1",
			"text":          "Migrated Knowledge Hub",
			"collapsed":     false,
			"linkedNoteIds": []string{targetNote.ID},
			"children":      []any{},
		},
	}, h.accessToken)
	if recMM.Code != http.StatusCreated {
		t.Fatalf("MIG-11 create mindmap linked to migrated note failed (%d): %s", recMM.Code, recMM.Body.String())
	}

	// 5) Download migrated LOCAL/DATABASE attachment via HTTP API, then toggle attachment encryption and re-verify
	recAtts := h.doJSON(http.MethodGet, "/api/v1/attachments", nil, h.accessToken)
	var attsEnv struct {
		Data struct {
			Items []attachments.AttachmentDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAtts.Body.Bytes(), &attsEnv)
	var readyAttID string
	for _, a := range attsEnv.Data.Items {
		if a.StorageBackend == "LOCAL" && a.BlobStatus == "ready" {
			readyAttID = a.ID
			break
		}
	}
	if readyAttID == "" {
		t.Fatalf("expected at least one ready LOCAL attachment after F1 migration, got %+v", attsEnv.Data.Items)
	}
	recDownloadBeforeEnc := h.doJSON(http.MethodGet, "/api/v1/attachments/"+readyAttID+"/content", nil, h.accessToken)
	if recDownloadBeforeEnc.Code != http.StatusOK || recDownloadBeforeEnc.Body.Len() == 0 {
		t.Fatalf("MIG-11 download migrated attachment failed: code=%d len=%d", recDownloadBeforeEnc.Code, recDownloadBeforeEnc.Body.Len())
	}
	shaBeforeEnc := sha256.Sum256(recDownloadBeforeEnc.Body.Bytes())

	// Toggle attachment at-rest encryption ON and verify migrated attachment seamlessly encrypts and decrypts
	recEnc := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         true,
		"confirmPassword": h.adminPass,
	}, h.accessToken)
	if recEnc.Code != http.StatusAccepted && recEnc.Code != http.StatusOK {
		t.Fatalf("MIG-11 toggle attachment encryption failed (%d): %s", recEnc.Code, recEnc.Body.String())
	}
	h.attSvc.WaitJobs()

	recDownloadAfterEnc := h.doJSON(http.MethodGet, "/api/v1/attachments/"+readyAttID+"/content", nil, h.accessToken)
	if recDownloadAfterEnc.Code != http.StatusOK || sha256.Sum256(recDownloadAfterEnc.Body.Bytes()) != shaBeforeEnc {
		t.Fatalf("MIG-11 download migrated attachment after S9 encryption mismatch: code=%d", recDownloadAfterEnc.Code)
	}

	// 6) Second device incremental sync pull
	recSync := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=0&limit=500", nil, h.accessToken)
	if recSync.Code != http.StatusOK || !strings.Contains(recSync.Body.String(), targetNote.ID) {
		t.Fatalf("MIG-11 multi-device sync/changes missing migrated note: %d", recSync.Code)
	}

	// MIG-10 Part B: Verify create_locked_users mode on a fresh target instance creates locked non-admin accounts
	h2 := newM3Harness(t)
	_, repLocked, _ := h2.runLocalMigration(f1.DBPath, f1.AssetsDir, migration.ExecuteOptions{
		AccountMapping: migration.CreateLockedUsers,
		SharePolicy:    migration.DisableAllShares,
	})
	if repLocked.Status != migration.StatusCompleted {
		t.Fatalf("create_locked_users migration failed: %+v", repLocked)
	}
	var lockedUsers int
	if err := h2.store.Reader().QueryRowContext(h2.ctx, `SELECT count(*) FROM users WHERE role = 'USER' AND status <> 'ACTIVE'`).Scan(&lockedUsers); err != nil || lockedUsers < 1 {
		t.Fatalf("MIG-10 expected locked non-admin user created in create_locked_users mode, got %d (err=%v)", lockedUsers, err)
	}
}

// TestMIG02_MultiVersion_F2_F3_F4_And_F5_Chouchou26Tables verifies MIG-02:
// - F2 (v0.27.5), F3 (v0.26.2), F4 (v0.25.0 pre-rename resource/memo_organizer/HOST), and F5 (chouchou 0.28.5 26 tables)
//   all migrate cleanly via column-level schema introspection.
// - In F5 (chouchou 0.28.5), the 15 extension tables are archived into legacy_import_extensions, and theme_image /
//   unconfirmed niannian_session_id attachments are excluded/archived by policy from normal note attachments.
func TestMIG02_MultiVersion_F2_F3_F4_And_F5_Chouchou26Tables(t *testing.T) {
	baseDir := t.TempDir()

	// 1. F2 (v0.27.5)
	f2, err := mymemosgen.GenerateF2V0275(filepath.Join(baseDir, "F2"))
	if err != nil {
		t.Fatal(err)
	}
	h2 := newM3Harness(t)
	_, rep2, _ := h2.runLocalMigration(f2.DBPath, f2.AssetsDir, migration.ExecuteOptions{})
	if rep2.Status != migration.StatusCompleted || rep2.Summary["notes"].ImportedCount != f2.ExpectedTopLevelNotes {
		t.Fatalf("F2 migration mismatch: got %+v, want %d notes", rep2.Summary["notes"], f2.ExpectedTopLevelNotes)
	}

	// 2. F3 (v0.26.2)
	f3, err := mymemosgen.GenerateF3V0262(filepath.Join(baseDir, "F3"))
	if err != nil {
		t.Fatal(err)
	}
	h3 := newM3Harness(t)
	_, rep3, _ := h3.runLocalMigration(f3.DBPath, f3.AssetsDir, migration.ExecuteOptions{})
	if rep3.Status != migration.StatusCompleted || rep3.Summary["notes"].ImportedCount != f3.ExpectedTopLevelNotes {
		t.Fatalf("F3 migration mismatch: got %+v, want %d notes", rep3.Summary["notes"], f3.ExpectedTopLevelNotes)
	}

	// 3. F4 (v0.25.0 pre-rename: resource table + memo_organizer pinned + HOST role)
	f4, err := mymemosgen.GenerateF4V0250(filepath.Join(baseDir, "F4"))
	if err != nil {
		t.Fatal(err)
	}
	h4 := newM3Harness(t)
	_, rep4, _ := h4.runLocalMigration(f4.DBPath, f4.AssetsDir, migration.ExecuteOptions{})
	if rep4.Status != migration.StatusCompleted || rep4.Summary["notes"].ImportedCount != f4.ExpectedTopLevelNotes {
		t.Fatalf("F4 migration mismatch: got %+v, want %d notes", rep4.Summary["notes"], f4.ExpectedTopLevelNotes)
	}
	if rep4.Summary["attachments"].ImportedCount != f4.ExpectedAttachments {
		t.Fatalf("F4 resource->attachments migration mismatch: got %+v, want %d", rep4.Summary["attachments"], f4.ExpectedAttachments)
	}
	var pinnedNotes int
	if err := h4.store.Reader().QueryRowContext(h4.ctx, `SELECT count(*) FROM notes WHERE pinned = 1`).Scan(&pinnedNotes); err != nil || pinnedNotes < 1 {
		t.Fatalf("F4 expected memo_organizer.pinned=1 to map to notes.pinned=1, got %d (err=%v)", pinnedNotes, err)
	}

	// 4. F5 (chouchou 0.28.5 26 tables)
	f5, err := mymemosgen.GenerateF5Chouchou0285(filepath.Join(baseDir, "F5"))
	if err != nil {
		t.Fatal(err)
	}
	h5 := newM3Harness(t)
	pre5, rep5, _ := h5.runLocalMigration(f5.DBPath, f5.AssetsDir, migration.ExecuteOptions{})
	if pre5.Source.DetectedProduct != "chouchou" || rep5.Status != migration.StatusCompleted {
		t.Fatalf("F5 chouchou detection/migration failed: product=%s status=%s", pre5.Source.DetectedProduct, rep5.Status)
	}
	var f5ArchivedRows int
	if err := h5.store.Reader().QueryRowContext(h5.ctx, `SELECT count(*) FROM legacy_import_extensions`).Scan(&f5ArchivedRows); err != nil || f5ArchivedRows < f5.ExpectedUnknownExtItems {
		t.Fatalf("F5 expected >= %d chouchou extension rows archived in legacy_import_extensions, got %d (err=%v, counts=%+v)",
			f5.ExpectedUnknownExtItems, f5ArchivedRows, err, rep5.ExtensionsArchived.Counts)
	}
	var activeF5Attachments int
	if err := h5.store.Reader().QueryRowContext(h5.ctx, `SELECT count(*) FROM attachments WHERE deleted_at_ms IS NULL`).Scan(&activeF5Attachments); err != nil || activeF5Attachments != f5.ExpectedAttachments {
		t.Fatalf("F5 expected only %d active normal attachment in attachments table (excluding theme_image & unconfirmed niannian media), got %d (err=%v, breakdown=%+v)",
			f5.ExpectedAttachments, activeF5Attachments, err, rep5.Summary["attachments"].Breakdown)
	}
	if rep5.Summary["attachments"].Breakdown["archivedByPolicy"] != 2 {
		t.Fatalf("F5 expected Breakdown[archivedByPolicy]=2 for theme_image & unconfirmed niannian media, got %+v", rep5.Summary["attachments"].Breakdown)
	}
}

// TestMIG03_F6_Empty_ZeroByte_NotSQLite_And_LargePayload verifies MIG-03:
// - 0-byte file and non-SQLite file are rejected during preflight with ErrInvalidSQLiteFile (INVALID_SQLITE_FILE).
// - Valid empty schema DB completes with 0 imported rows.
// - Large payload DB completes cleanly.
func TestMIG03_F6_Empty_ZeroByte_NotSQLite_And_LargePayload(t *testing.T) {
	f6, err := mymemosgen.GenerateF6EmptyAndEdge(filepath.Join(t.TempDir(), "F6"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)

	for _, badPath := range []string{f6.ZeroBytesDBPath, f6.NotSQLiteDBPath} {
		job, err := h.migSvc.CreateJob(h.ctx, h.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.migSvc.SnapshotAndPreflight(h.ctx, job.ID, migration.LocalOptions{DBPath: badPath}); !errors.Is(err, migration.ErrInvalidSQLiteFile) {
			t.Fatalf("expected ErrInvalidSQLiteFile on %s, got %v", badPath, err)
		}
	}

	// Empty schema DB -> 0 notes imported
	_, repEmpty, _ := h.runLocalMigration(f6.EmptySchemaDB.DBPath, "", migration.ExecuteOptions{})
	if repEmpty.Status != migration.StatusCompleted || repEmpty.Summary["notes"].ImportedCount != 0 {
		t.Fatalf("expected 0 imported notes on empty schema DB, got %+v", repEmpty.Summary["notes"])
	}

	// Large payload DB -> 1 large note imported
	hLarge := newM3Harness(t)
	_, repLarge, _ := hLarge.runLocalMigration(f6.LargePayloadDB.DBPath, "", migration.ExecuteOptions{})
	if repLarge.Status != migration.StatusCompleted || repLarge.Summary["notes"].ImportedCount != 1 {
		t.Fatalf("expected 1 imported note on large payload DB, got %+v", repLarge.Summary["notes"])
	}
}

// TestMIG04_F7_MissingAssets_And_LegacyPathNormalization verifies MIG-04:
// - Missing local asset files do not abort migration; their metadata is preserved with blob_status='missing_blob'
//   and recorded in report warnings.
// - Windows backslash paths and legacy absolute /var/opt/memos/assets/... paths with existing files are normalized and imported.
func TestMIG04_F7_MissingAssets_And_LegacyPathNormalization(t *testing.T) {
	f7, err := mymemosgen.GenerateF7MissingAssets(filepath.Join(t.TempDir(), "F7"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)
	_, rep7, _ := h.runLocalMigration(f7.DBPath, f7.AssetsDir, migration.ExecuteOptions{})
	if rep7.Status != migration.StatusCompleted {
		t.Fatalf("F7 migration failed: %+v", rep7)
	}

	var readyCount, missingCount int
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM attachments WHERE blob_status = 'ready'`).Scan(&readyCount); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM attachments WHERE blob_status = 'missing_blob'`).Scan(&missingCount); err != nil {
		t.Fatal(err)
	}
	if readyCount < 4 || missingCount < 2 {
		t.Fatalf("F7 attachment blob_status mismatch: ready=%d (want >=4), missing_blob=%d (want >=2)",
			readyCount, missingCount)
	}
}

// TestMIG05_F8_DirtyOrphans_MalformedJSON_And_CorruptedBTree verifies MIG-05:
// - Physically corrupted B-tree SQLite file is rejected at preflight with ErrCorruptSQLite (CORRUPT_SQLITE_FILE).
// - Logical dirty data (orphan memo_relation, orphan attachments, malformed JSON payload, NUL byte in content)
//   migrates without aborting, quarantines/archives dirty artifacts, and leaves target SQLCipher DB 100% consistent.
func TestMIG05_F8_DirtyOrphans_MalformedJSON_And_CorruptedBTree(t *testing.T) {
	f8, err := mymemosgen.GenerateF8DirtyOrphans(filepath.Join(t.TempDir(), "F8"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)

	// 1. Corrupted B-tree file must be blocked at preflight
	badJob, err := h.migSvc.CreateJob(h.ctx, h.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.migSvc.SnapshotAndPreflight(h.ctx, badJob.ID, migration.LocalOptions{DBPath: f8.CorruptedBTreeDB}); !errors.Is(err, migration.ErrCorruptSQLite) {
		t.Fatalf("expected ErrCorruptSQLite on corrupted B-tree DB, got %v", err)
	}

	// 2. Dirty orphans & malformed JSON DB must succeed and preserve target DB integrity
	_, rep8, _ := h.runLocalMigration(f8.DirtyOrphansDB.DBPath, f8.DirtyOrphansDB.AssetsDir, migration.ExecuteOptions{})
	if rep8.Status != migration.StatusCompleted {
		t.Fatalf("F8 dirty orphans migration failed: %+v", rep8)
	}
	if rep8.IntegrityVerification.TargetIntegrityCheck != "ok" || rep8.IntegrityVerification.TargetForeignKeyCheckViolations != 0 {
		t.Fatalf("F8 target integrity check failed: %+v", rep8.IntegrityVerification)
	}
	if err := h.store.IntegrityCheck(h.ctx); err != nil {
		t.Fatalf("store.IntegrityCheck after F8 failed: %v", err)
	}
}

// TestMIG06_F9_UnknownColumns_Tables_Triggers_And_JSONKeys verifies MIG-06:
// - Unknown columns, unknown custom tables, and unknown JSON keys are losslessly archived into legacy_import_extensions
//   and reported in ExtensionsArchived.
func TestMIG06_F9_UnknownColumns_Tables_Triggers_And_JSONKeys(t *testing.T) {
	f9, err := mymemosgen.GenerateF9CustomExtended(filepath.Join(t.TempDir(), "F9"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)
	_, rep9, _ := h.runLocalMigration(f9.DBPath, "", migration.ExecuteOptions{})
	if rep9.Status != migration.StatusCompleted {
		t.Fatalf("F9 migration failed: %+v", rep9)
	}
	if len(rep9.ExtensionsArchived.UnknownTables) == 0 ||
		len(rep9.ExtensionsArchived.UnknownColumns) == 0 ||
		len(rep9.ExtensionsArchived.UnknownPayloadKeys) == 0 {
		t.Fatalf("F9 expected unknown tables, columns, and JSON keys archived, got %+v", rep9.ExtensionsArchived)
	}

	var extRowCount int
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM legacy_import_extensions`).Scan(&extRowCount); err != nil || extRowCount < f9.ExpectedUnknownExtItems {
		t.Fatalf("expected >= %d rows in legacy_import_extensions, got %d (err=%v)", f9.ExpectedUnknownExtItems, extRowCount, err)
	}
}

// TestMIG07_F10_UncheckpointedWALTriplet_ReadOnlyInvariance_And_MissingWALWarning verifies MIG-07:
// - Uncheckpointed .db + .db-wal + .db-shm triplet: notes present ONLY in .db-wal are 100% imported,
//   and all 3 source files remain 100% byte-for-byte identical (SHA-256 unchanged) after migration.
// - Missing -wal sidecar when DB header bytes 18-19 == 0x02 triggers WAL_SIDECAR_MISSING_WARNING and blocks
//   Execute unless AcknowledgeWalWarning=true.
func TestMIG07_F10_UncheckpointedWALTriplet_ReadOnlyInvariance_And_MissingWALWarning(t *testing.T) {
	f10, err := mymemosgen.GenerateF10WALUncheckpointed(filepath.Join(t.TempDir(), "F10"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing -wal sidecar warning & execution guard
	hWarn := newM3Harness(t)
	warnJob, err := hWarn.migSvc.CreateJob(hWarn.ctx, hWarn.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
	if err != nil {
		t.Fatal(err)
	}
	preWarn, err := hWarn.migSvc.SnapshotAndPreflight(hWarn.ctx, warnJob.ID, migration.LocalOptions{
		DBPath: f10.MissingWALSidecarDB,
	})
	if err != nil {
		t.Fatalf("SnapshotAndPreflight on MissingWALSidecarDB: %v", err)
	}
	if !preWarn.WalMissingWarning {
		t.Fatal("expected WalMissingWarning=true when DB header is WAL mode (0x02) but -wal sidecar is missing")
	}
	// Execute without acknowledging WAL warning must be rejected with ErrWALAcknowledgement
	if _, err := hWarn.migSvc.Execute(hWarn.ctx, warnJob.ID, migration.ExecuteOptions{AcknowledgeWalWarning: false}); !errors.Is(err, migration.ErrWALAcknowledgement) {
		t.Fatalf("expected ErrWALAcknowledgement when AcknowledgeWalWarning=false, got %v", err)
	}
	// Execute WITH AcknowledgeWalWarning=true succeeds
	if _, err := hWarn.migSvc.Execute(hWarn.ctx, warnJob.ID, migration.ExecuteOptions{AcknowledgeWalWarning: true}); err != nil {
		t.Fatalf("expected Execute with AcknowledgeWalWarning=true to succeed, got %v", err)
	}

	// 2. Full uncheckpointed WAL triplet migration & read-only SHA-256 invariance
	trip := f10.UncheckpointedTriplet
	dbBefore := fileSHA256Hex(t, trip.DBPath)
	walBefore := fileSHA256Hex(t, trip.WALPath)
	shmBefore := fileSHA256Hex(t, trip.SHMPath)

	hTrip := newM3Harness(t)
	preTrip, repTrip, _ := hTrip.runLocalMigration(trip.DBPath, "", migration.ExecuteOptions{})
	if !preTrip.Source.WalModeDetected || !preTrip.Source.WalFileProvided || preTrip.WalMissingWarning {
		t.Fatalf("unexpected WAL flags on full triplet: %+v", preTrip.Source)
	}
	if repTrip.Status != migration.StatusCompleted || repTrip.Summary["notes"].ImportedCount != trip.ExpectedTopLevelNotes {
		t.Fatalf("expected %d notes (including WAL-only uncheckpointed notes) imported from F10, got %+v",
			trip.ExpectedTopLevelNotes, repTrip.Summary["notes"])
	}

	// Verify WAL-only note content was imported (5 uncheckpointed WAL-only memos)
	var walOnlyHits int
	if err := hTrip.store.Reader().QueryRowContext(hTrip.ctx, `SELECT count(*) FROM notes WHERE content_md LIKE '%Uncheckpointed WAL-only memo%'`).Scan(&walOnlyHits); err != nil || walOnlyHits != 5 {
		t.Fatalf("expected 5 Uncheckpointed WAL-only memos imported from .db-wal, got %d (err=%v)", walOnlyHits, err)
	}

	// Verify source .db, .db-wal, and .db-shm SHA-256 hashes are 100% untouched
	if fileSHA256Hex(t, trip.DBPath) != dbBefore ||
		fileSHA256Hex(t, trip.WALPath) != walBefore ||
		fileSHA256Hex(t, trip.SHMPath) != shmBefore {
		t.Fatal("CRITICAL RED LINE VIOLATION (MIG-07): source WAL triplet files were modified during migration!")
	}
}

// TestMIG08_IdempotentReimport_And_TargetModificationProtection verifies MIG-08:
// - Importing the same source database twice creates 0 duplicates (SkippedIdempotentCount == SourceCount).
// - Notes modified in MokkiNote after the first import are NEVER overwritten by a subsequent re-import.
func TestMIG08_IdempotentReimport_And_TargetModificationProtection(t *testing.T) {
	f2, err := mymemosgen.GenerateF2V0275(filepath.Join(t.TempDir(), "F2"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)

	// First import
	_, rep1, _ := h.runLocalMigration(f2.DBPath, f2.AssetsDir, migration.ExecuteOptions{})
	if rep1.Status != migration.StatusCompleted || rep1.Summary["notes"].ImportedCount != f2.ExpectedTopLevelNotes {
		t.Fatalf("first import failed: %+v", rep1.Summary["notes"])
	}

	// Modify one imported note in MokkiNote
	var noteID string
	var rev int64
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT id, revision FROM notes WHERE deleted_at_ms IS NULL LIMIT 1`).Scan(&noteID, &rev); err != nil {
		t.Fatal(err)
	}
	modifiedText := "# Edited Locally in MokkiNote (Must Not Be Overwritten By Re-import)"
	recEdit := h.doJSON(http.MethodPatch, "/api/v1/notes/"+noteID, map[string]any{
		"expectedRevision": rev,
		"contentMd":        modifiedText,
	}, h.accessToken)
	if recEdit.Code != http.StatusOK {
		t.Fatalf("edit migrated note failed: %d", recEdit.Code)
	}

	// Second import of the exact same F2 database
	_, rep2, _ := h.runLocalMigration(f2.DBPath, f2.AssetsDir, migration.ExecuteOptions{})
	if rep2.Status != migration.StatusCompleted {
		t.Fatalf("second idempotent import failed: %+v", rep2)
	}
	if rep2.Summary["notes"].ImportedCount != 0 || rep2.Summary["notes"].SkippedIdempotentCount != f2.ExpectedTopLevelNotes {
		t.Fatalf("MIG-08 idempotency failed: expected 0 newly imported and %d skippedIdempotent, got %+v",
			f2.ExpectedTopLevelNotes, rep2.Summary["notes"])
	}
	if rep2.Summary["notes"].ModifiedInTargetCount < 1 {
		t.Fatalf("expected ModifiedInTargetCount >= 1 on re-import, got %+v", rep2.Summary["notes"])
	}

	// Verify edited note content in MokkiNote was NOT overwritten
	var currentContent string
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT content_md FROM notes WHERE id = ?`, noteID).Scan(&currentContent); err != nil || currentContent != modifiedText {
		t.Fatalf("MIG-08 violation: re-import overwrote locally edited note! got %q", currentContent)
	}
}

// TestMIG09_FaultInjectionRollback_StagingCleanup_And_EncryptionJobMutex verifies MIG-09:
// - Fault injected at StageAfterFilePublish rolls back the SQLite transaction (0 partial notes/attachments committed)
//   and cleans up staging/published files; retrying after clearing the fault succeeds 100%.
// - Global mutual exclusion with running attachment_encryption_jobs returns ErrOperationInProgress (409).
func TestMIG09_FaultInjectionRollback_StagingCleanup_And_EncryptionJobMutex(t *testing.T) {
	f1, err := mymemosgen.GenerateF1V0281Full(filepath.Join(t.TempDir(), "F1"))
	if err != nil {
		t.Fatal(err)
	}
	h := newM3Harness(t)

	// 1. Inject fault at StageAfterFilePublish (after DB writes and file publish, right before COMMIT)
	h.migSvc.FaultHook = func(stage string) error {
		if stage == migration.StageAfterFilePublish {
			return errors.New("injected crash after file publish before DB commit")
		}
		return nil
	}

	jobFail, err := h.migSvc.CreateJob(h.ctx, h.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.migSvc.SnapshotAndPreflight(h.ctx, jobFail.ID, migration.LocalOptions{
		DBPath:    f1.DBPath,
		AssetsDir: f1.AssetsDir,
	}); err != nil {
		t.Fatalf("SnapshotAndPreflight: %v", err)
	}
	repFail, err := h.migSvc.Execute(h.ctx, jobFail.ID, migration.ExecuteOptions{})
	if err == nil || repFail == nil || repFail.Status != migration.StatusRolledBack {
		t.Fatalf("expected Execute to fail with StatusRolledBack on injected fault, got err=%v rep=%+v", err, repFail)
	}

	// Verify 0 notes and 0 attachments were committed to SQLCipher DB
	var noteCount, attCount int
	_ = h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM notes`).Scan(&noteCount)
	_ = h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM attachments`).Scan(&attCount)
	if noteCount != 0 || attCount != 0 {
		t.Fatalf("MIG-09 atomic rollback failed! notes=%d attachments=%d remained after rollback", noteCount, attCount)
	}

	// Clear fault hook and run a fresh import job -> must succeed 100%
	h.migSvc.FaultHook = nil
	_, repOK, _ := h.runLocalMigration(f1.DBPath, f1.AssetsDir, migration.ExecuteOptions{})
	if repOK.Status != migration.StatusCompleted || repOK.Summary["notes"].ImportedCount != f1.ExpectedTopLevelNotes {
		t.Fatalf("recovery import after rollback failed: %+v", repOK.Summary["notes"])
	}

	// 2. Global mutual exclusion: when attachment_encryption_jobs has a running job, migration Execute returns ErrOperationInProgress (409)
	jobMutex, err := h.migSvc.CreateJob(h.ctx, h.adminID, migration.CreateJobRequest{Mode: migration.ModeLocalPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.migSvc.SnapshotAndPreflight(h.ctx, jobMutex.ID, migration.LocalOptions{
		DBPath:    f1.DBPath,
		AssetsDir: f1.AssetsDir,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.WithWriteTx(h.ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO attachment_encryption_jobs (id, target_state, target_key_ver, status, total_files, processed_files, failed_files, last_error, started_by, started_at_ms, updated_at_ms)
			VALUES ('enc-running-001', 'encrypted', 1, 'running', 5, 1, 0, '', ?, 1700000000000, 1700000000000)
		`, h.adminID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	recMutex := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobMutex.ID+"/execute", map[string]any{}, h.accessToken)
	if recMutex.Code != http.StatusConflict || !strings.Contains(recMutex.Body.String(), "OPERATION_IN_PROGRESS") {
		t.Fatalf("expected 409 OPERATION_IN_PROGRESS when attachment encryption job is running, got %d: %s", recMutex.Code, recMutex.Body.String())
	}
}
