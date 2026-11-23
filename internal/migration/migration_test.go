package migration

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
	"github.com/hidxt/mokkinote/tests/fixtures/mymemosgen"
)

const adminID = "migration-test-admin"

type testService struct {
	*Service
	t   *testing.T
	ctx context.Context
}

func setup(t *testing.T) testService {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	keys := &crypto.UnlockedKeys{DEKDB: [32]byte{1}, KEKAttach: [32]byte{2}, ActiveAttachKeyVer: 7}
	store, err := db.Open(ctx, filepath.Join(dir, "target.db"), keys.DEKDB)
	must(t, err)
	t.Cleanup(func() { must(t, store.Close()) })
	must(t, store.Migrate(ctx))
	s := testService{NewService(store, keys, msync.NewHub(), dir, filepath.Join(dir, "attachments"), func() time.Time {
		return time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	}), t, ctx}
	s.write(`INSERT INTO users(id,username,role,status,password_hash,created_at_ms,updated_at_ms)
		VALUES (?, 'admin','ADMIN','ACTIVE','new-admin-verifier',1,1)`, adminID)
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s testService) write(stmt string, args ...any) {
	s.t.Helper()
	_, err := s.store.Writer().ExecContext(s.ctx, stmt, args...)
	must(s.t, err)
}

func (s testService) eqCount(query string, want int) {
	s.t.Helper()
	var count int
	must(s.t, s.store.Reader().QueryRowContext(s.ctx, query).Scan(&count))
	if count != want {
		s.t.Fatalf("%s returned %d, want %d", query, count, want)
	}
}

func (s testService) job(mode string) string {
	s.t.Helper()
	job, err := s.CreateJob(s.ctx, adminID, CreateJobRequest{Mode: mode})
	must(s.t, err)
	if job.Status != StatusCreated || job.Mode != mode {
		s.t.Fatalf("new job %+v", job)
	}
	return job.ID
}

func (s testService) preflightFixture(f mymemosgen.FixtureInfo) (string, *Preflight) {
	s.t.Helper()
	id := s.job(ModeLocalPath)
	pre, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{DBPath: f.DBPath, AssetsDir: f.AssetsDir})
	must(s.t, err)
	if pre.Source.DetectedSchemaVersion != f.SchemaVersion || !pre.Source.SourceFilesVerifiedReadOnly {
		s.t.Fatalf("preflight source %+v", pre.Source)
	}
	return id, pre
}

func (s testService) executeFixture(id string, opts ExecuteOptions) *Report {
	s.t.Helper()
	report, err := s.Execute(s.ctx, id, opts)
	must(s.t, err)
	if report.Status != StatusCompleted || !report.Source.SourceFilesVerifiedReadOnly || report.IntegrityVerification.TargetIntegrityCheck != "ok" {
		s.t.Fatalf("report %+v", report)
	}
	for name, c := range report.Summary {
		if c.SourceCount != c.ImportedCount+c.SkippedIdempotentCount+c.QuarantinedOrphanCount {
			s.t.Fatalf("%s does not reconcile: %+v", name, c)
		}
	}
	if _, err := os.Stat(s.jobPath(id)); !errors.Is(err, os.ErrNotExist) {
		s.t.Fatalf("job scratch not removed: %v", err)
	}
	return report
}

func TestFullMigrationAndReimport(t *testing.T) {
	s := setup(t)
	f, err := mymemosgen.GenerateF1V0281Full(t.TempDir())
	must(t, err)
	id, pre := s.preflightFixture(f)
	if len(pre.Users) != f.ExpectedUsers || pre.TableCounts["memo_share"] != 2 || pre.OrphanCount != 0 || pre.MissingAttachmentCount != 0 {
		t.Fatalf("unexpected preflight %+v", pre)
	}
	ch, unsubscribe := s.SubscribeProgress(id)
	defer unsubscribe()
	hints, unsync := s.hub.Subscribe(adminID)
	defer unsync()
	report := s.executeFixture(id, ExecuteOptions{})
	var last Progress
	for len(ch) > 0 {
		last = <-ch
	}
	if last.Status != StatusCompleted || last.Percent != 100 {
		t.Fatalf("final progress %+v", last)
	}
	select {
	case hint := <-hints:
		if hint.Seq == 0 {
			t.Fatalf("invalid sync hint %+v", hint)
		}
	default:
		t.Fatal("missing sync hint")
	}
	s.eqCount("SELECT count(*) FROM notes", f.ExpectedTopLevelNotes)
	s.eqCount("SELECT count(*) FROM notes_fts", f.ExpectedTopLevelNotes)
	s.eqCount("SELECT count(*) FROM note_comments", f.ExpectedComments)
	s.eqCount("SELECT count(*) FROM note_comments c JOIN note_comments p ON p.id=c.parent_comment_id AND p.note_id=c.note_id", 1)
	s.eqCount("SELECT count(*) FROM note_links", f.ExpectedReferenceLinks)
	s.eqCount("SELECT count(*) FROM attachments", f.ExpectedAttachments)
	s.eqCount("SELECT count(*) FROM note_attachments", f.ExpectedAttachments-1)
	s.eqCount("SELECT count(*) FROM note_reactions", f.ExpectedReactions)
	s.eqCount("SELECT count(*) FROM note_shares WHERE enabled=0 AND revoked_at_ms IS NOT NULL", f.ExpectedShares)
	s.eqCount("SELECT count(*) FROM saved_filters", 2)
	s.eqCount("SELECT count(*) FROM attachments WHERE storage_backend='S3' AND storage_path='2026/cloud_photo.jpg'", 1)
	s.eqCount("SELECT count(*) FROM attachments WHERE motion_meta_json IS NOT NULL", 2)
	s.eqCount("SELECT count(*) FROM users WHERE password_hash='new-admin-verifier'", 1)
	s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE raw_payload_json LIKE '%DO_NOT_LEAK%'", 0)
	s.eqCount("SELECT count(*) FROM attachments WHERE external_meta_json LIKE '%DO_NOT_LEAK%'", 0)
	if report.IntegrityVerification.ContentHashMatchedCount != 25 || report.IntegrityVerification.AttachmentBytesVerifiedCount != 8 {
		t.Fatalf("integrity %+v", report.IntegrityVerification)
	}
	raw, err := s.GetReportJSON(s.ctx, id)
	must(t, err)
	markdown, err := s.GetReportMarkdown(s.ctx, id)
	must(t, err)
	for _, secret := range []string{"DO_NOT_LEAK", "password_hash", "share-active-token", "additionalScript", "secretKey", f.DBPath, "comment-uid-2001"} {
		if strings.Contains(string(raw), secret) || strings.Contains(markdown, secret) {
			t.Fatalf("leaked %q", secret)
		}
	}
	data, err := os.ReadFile(f.DBPath)
	must(t, err)
	if shaBytes(data) != f.DBSHA256 {
		t.Fatal("source changed")
	}
	s.write("UPDATE notes SET content_md='private edit' WHERE legacy_uid='memo-uid-1001'")
	retry, pre := s.preflightFixture(f)
	if pre.ExistingEntityCount == 0 {
		t.Fatal("missing preflight idempotency hits")
	}
	r := s.executeFixture(retry, ExecuteOptions{SharePolicy: PreserveActiveShares})
	if c := r.Summary["notes"]; c.SkippedIdempotentCount != 20 || c.ModifiedInTargetCount != 1 {
		t.Fatalf("reimport %+v", c)
	}
	s.eqCount("SELECT count(*) FROM notes WHERE content_md='private edit'", 1)
	s.eqCount("SELECT count(*) FROM note_shares WHERE enabled=1", 0)
	active, err := s.ListJobs(s.ctx, adminID, true)
	must(t, err)
	if len(active) != 0 {
		t.Fatalf("active %+v", active)
	}
	if _, err := s.ListJobs(s.ctx, "missing", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin check %v", err)
	}
}

func TestLegacyFixtures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		generate func(string) (mymemosgen.FixtureInfo, error)
	}{
		{"0.27", mymemosgen.GenerateF2V0275},
		{"0.26", mymemosgen.GenerateF3V0262},
		{"resource and organizer", mymemosgen.GenerateF4V0250},
		{"chouchou", mymemosgen.GenerateF5Chouchou0285},
		{"local paths", mymemosgen.GenerateF7MissingAssets},
		{"custom extensions", mymemosgen.GenerateF9CustomExtended},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t)
			f, err := tc.generate(t.TempDir())
			must(t, err)
			id, _ := s.preflightFixture(f)
			r := s.executeFixture(id, ExecuteOptions{AccountMapping: CreateLockedUsers, SharePolicy: PreserveActiveShares})
			s.eqCount("SELECT count(*) FROM users WHERE role='USER' AND password_algo='locked' AND password_hash='!'", f.ExpectedUsers)
			s.eqCount("SELECT count(*) FROM notes", f.ExpectedTopLevelNotes)
			s.eqCount("SELECT count(*) FROM note_comments", f.ExpectedComments)
			s.eqCount("SELECT count(*) FROM attachments", f.ExpectedAttachments)
			switch tc.name {
			case "resource and organizer":
				s.eqCount("SELECT count(*) FROM notes WHERE pinned=1 AND legacy_uid='m-0253-pinned'", 1)
			case "chouchou":
				if r.Source.DetectedProduct != "chouchou" || r.Summary["attachments"].Breakdown["archivedByPolicy"] != 2 {
					t.Fatalf("chouchou %+v", r)
				}
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE source_table='ledger_record' AND raw_payload_json LIKE '%qlWqVQ==%'", 1)
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE source_table IN ('crypto_key','crypto_key_slot','ai_credential')", 0)
			case "local paths":
				s.eqCount("SELECT count(*) FROM attachments WHERE blob_status='ready'", 4)
				s.eqCount("SELECT count(*) FROM attachments WHERE blob_status='missing_blob'", 3)
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE extension_kind='quarantined_orphan' AND source_table='attachment'", 1)
			case "custom extensions":
				if len(r.ExtensionsArchived.UnknownTables) == 0 || len(r.ExtensionsArchived.UnknownColumns) != 2 || len(r.ExtensionsArchived.UnknownPayloadKeys) != 3 {
					t.Fatalf("extension report %+v", r.ExtensionsArchived)
				}
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE extension_kind='unknown_table' AND source_table='custom_ai_summaries'", 2)
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE extension_kind='unknown_column' AND raw_payload_json LIKE '%custom_mood%'", 2)
				s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE extension_kind='unknown_json_keys' AND raw_payload_json LIKE '%claudeCustomDigest%'", 1)
			}
		})
	}
}

func TestOrphansAndCorruption(t *testing.T) {
	s := setup(t)
	f, err := mymemosgen.GenerateF8DirtyOrphans(t.TempDir())
	must(t, err)
	id, _ := s.preflightFixture(f.DirtyOrphansDB)
	r := s.executeFixture(id, ExecuteOptions{})
	s.eqCount("SELECT count(*) FROM notes", 3)
	s.eqCount("SELECT count(*) FROM note_comments", 0)
	s.eqCount("SELECT count(*) FROM note_attachments", 0)
	s.eqCount("SELECT count(*) FROM attachments WHERE blob_status='ready'", 1)
	s.eqCount("SELECT count(*) FROM tags WHERE name='fallbacktag'", 1)
	s.eqCount("SELECT count(*) FROM legacy_import_extensions WHERE raw_payload_json LIKE '%malformed_json_payload_missing_quote%'", 1)
	if r.Summary["comments"].QuarantinedOrphanCount != 1 || r.Summary["reactions"].QuarantinedOrphanCount != 1 || r.Summary["shares"].QuarantinedOrphanCount != 1 {
		t.Fatalf("orphan report %+v", r)
	}
	bad := s.job(ModeLocalPath)
	_, err = s.SnapshotAndPreflight(s.ctx, bad, LocalOptions{DBPath: f.CorruptedBTreeDB})
	if !errors.Is(err, ErrCorruptSQLite) {
		t.Fatalf("corruption error %v", err)
	}
	job, err := s.GetJob(s.ctx, bad)
	must(t, err)
	if job.Status != StatusPreflightFailed {
		t.Fatalf("corruption status %s", job.Status)
	}
	must(t, s.CancelOrCleanup(s.ctx, bad))
}

func captureWAL(t *testing.T) (withWAL, withoutWAL string) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "writer.db")
	writer, err := sql.Open("sqlite3", source)
	must(t, err)
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	_, err = writer.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;` + mymemosgen.LatestV0281DDL +
		`INSERT INTO system_setting(name,value) VALUES ('BASIC','{"schemaVersion":"0.28.1"}');
		  INSERT INTO user(id,username,password_hash) VALUES (1,'test','unused');
		  INSERT INTO memo(id,uid,creator_id,content) VALUES (1,'checkpointed',1,'checkpointed memo');
		  PRAGMA wal_checkpoint(TRUNCATE);
		  INSERT INTO memo(id,uid,creator_id,content) VALUES (2,'wal-only',1,'wal-only memo');`)
	must(t, err)
	withWAL = filepath.Join(dir, "copy # %25 (test) 数据.db")
	withoutWAL = filepath.Join(dir, "no-wal.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(source + suffix)
		must(t, err)
		must(t, os.WriteFile(withWAL+suffix, data, 0600))
		if suffix == "" {
			must(t, os.WriteFile(withoutWAL, data, 0600))
		}
	}
	return withWAL, withoutWAL
}

func TestWALSnapshotAndAcknowledgement(t *testing.T) {
	withWAL, withoutWAL := captureWAL(t)
	t.Run("WAL-only data", func(t *testing.T) {
		s := setup(t)
		id := s.job(ModeLocalPath)
		p, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{DBPath: withWAL})
		must(t, err)
		if !p.Source.WalModeDetected || !p.Source.WalFileProvided || p.WalMissingWarning {
			t.Fatalf("WAL %+v", p)
		}
		r := s.executeFixture(id, ExecuteOptions{})
		s.eqCount("SELECT count(*) FROM notes WHERE legacy_uid='wal-only'", 1)
		for _, kind := range []string{"db", "wal", "shm"} {
			if b := r.Source.SourceFileChecksums[kind+"Sha256Before"]; b == nil || b != r.Source.SourceFileChecksums[kind+"Sha256After"] {
				t.Fatalf("triplet hashes %+v", r.Source.SourceFileChecksums)
			}
		}
	})
	t.Run("missing WAL", func(t *testing.T) {
		s := setup(t)
		id := s.job(ModeLocalPath)
		p, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{DBPath: withoutWAL})
		must(t, err)
		if !p.WalMissingWarning || p.Warnings[0].Code != WarningWALMissing {
			t.Fatalf("WAL %+v", p)
		}
		if _, err := s.Execute(s.ctx, id, ExecuteOptions{}); !errors.Is(err, ErrWALAcknowledgement) {
			t.Fatalf("WAL guard %v", err)
		}
		r := s.executeFixture(id, ExecuteOptions{AcknowledgeWalWarning: true})
		if !r.Source.WalMissingWarningAcknowledged {
			t.Fatal("WAL acknowledgement absent")
		}
		s.eqCount("SELECT count(*) FROM notes", 1)
	})
}

func zipBytes(t *testing.T, name string, mode os.FileMode, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(mode)
	f, err := z.CreateHeader(h)
	must(t, err)
	_, err = f.Write(content)
	must(t, err)
	must(t, z.Close())
	return out.Bytes()
}

func (s testService) upload(id, kind string, data []byte) {
	s.t.Helper()
	total := max(1, (len(data)+ChunkSize-1)/ChunkSize)
	must(s.t, s.InitUpload(s.ctx, id, kind, total, shaBytes(data)))
	for i := total - 1; i >= 0; i-- {
		part := data[i*ChunkSize : min(len(data), (i+1)*ChunkSize)]
		must(s.t, s.UploadChunk(s.ctx, id, kind, i, total, shaBytes(part), part))
		must(s.t, s.UploadChunk(s.ctx, id, kind, i, total, shaBytes(part), part))
	}
	must(s.t, s.CompleteUpload(s.ctx, id, kind))
}

func TestUploadAndSecureZIP(t *testing.T) {
	f, err := mymemosgen.GenerateF4V0250(t.TempDir())
	must(t, err)
	data, err := os.ReadFile(f.DBPath)
	must(t, err)
	s := setup(t)
	id := s.job(ModeUpload)
	if err := s.UploadChunk(s.ctx, id, FileDB, 0, 1, "bad", data); !errors.Is(err, ErrChunkChecksum) {
		t.Fatalf("chunk check %v", err)
	}
	s.upload(id, FileDB, data)
	s.upload(id, FileAssetsZIP, zipBytes(t, "assets/example.bin", 0600, bytes.Repeat([]byte{2}, 1024)))
	_, err = s.SnapshotAndPreflight(s.ctx, id, LocalOptions{})
	must(t, err)
	reopened := testService{NewService(s.store, s.keys, s.hub, s.dataDir, s.attachmentsDir, s.clock), t, s.ctx}
	reopened.executeFixture(id, ExecuteOptions{})
	s.eqCount("SELECT count(*) FROM notes", 2)
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{"../escape", 0600}, {`assets\..\escape`, 0600}, {`\\host\share`, 0600}, {"C:/absolute", 0600},
		{"files/link", os.ModeSymlink | 0600}, {"assets/CON.txt", 0600}, {"assets/a:stream", 0600},
	} {
		id := s.job(ModeUpload)
		s.upload(id, FileDB, data)
		s.upload(id, FileAssetsZIP, zipBytes(t, tc.name, tc.mode, []byte("outside")))
		if _, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{}); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("zip %q: %v", tc.name, err)
		}
		must(t, s.CancelOrCleanup(s.ctx, id))
	}
	t.Run("4 MiB upload parts", func(t *testing.T) {
		id := s.job(ModeUpload)
		p := bytes.Repeat([]byte{5}, ChunkSize+1)
		s.upload(id, FileDB, p)
		if _, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{}); !errors.Is(err, ErrInvalidSQLiteFile) {
			t.Fatalf("chunk assembly: %v", err)
		}
		must(t, s.CancelOrCleanup(s.ctx, id))
	})
}

func TestAttachmentEncryptionAndMutualExclusion(t *testing.T) {
	s := setup(t)
	s.write(`INSERT INTO instance_settings(key,value_json,updated_at_ms) VALUES ('attachment_policy','{"encryption_enabled":true,"active_key_version":7}',1)`)
	f, err := mymemosgen.GenerateF4V0250(t.TempDir())
	must(t, err)
	legacy, err := sql.Open("sqlite3", f.DBPath)
	must(t, err)
	const blobSize = 2*65536 + 17
	_, err = legacy.Exec("UPDATE resource SET blob=zeroblob(?),size=?", blobSize, blobSize)
	must(t, errors.Join(err, legacy.Close()))
	id, _ := s.preflightFixture(f)
	s.write(`INSERT INTO attachment_encryption_jobs(id,target_state,target_key_ver,status,started_by,started_at_ms,updated_at_ms)
		VALUES ('other','encrypted',7,'running',?,1,1)`, adminID)
	if _, err := s.Execute(s.ctx, id, ExecuteOptions{}); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("job exclusion %v", err)
	}
	s.write("UPDATE attachment_encryption_jobs SET status='completed'")
	s.executeFixture(id, ExecuteOptions{})
	var meta crypto.ChunkMeta
	var rel, hash string
	var nonce []byte
	var size int64
	must(t, s.store.Reader().QueryRowContext(s.ctx, `SELECT id,owner_id,key_version,nonce_prefix,chunk_size_bytes,
		storage_path,plain_sha256,plain_size_bytes FROM attachments WHERE encryption_state='encrypted'`).
		Scan(&meta.AttachmentID, &meta.OwnerID, &meta.KeyVersion, &nonce, &meta.ChunkSize, &rel, &hash, &size))
	copy(meta.NoncePrefix[:], nonce)
	fh, err := os.Open(filepath.Join(s.attachmentsDir, filepath.FromSlash(rel)))
	must(t, err)
	defer fh.Close()
	var plaintext bytes.Buffer
	digest, err := crypto.DecryptStream(&plaintext, fh, meta, size, s.keys.KEKAttach)
	must(t, err)
	if hash != digest || !bytes.Equal(plaintext.Bytes(), make([]byte, blobSize)) || meta.KeyVersion != 7 {
		t.Fatalf("encrypted payload: hash=%s version=%d", hash, meta.KeyVersion)
	}
}

func TestReimportGrowingSource(t *testing.T) {
	s := setup(t)
	f, err := mymemosgen.GenerateF4V0250(t.TempDir())
	must(t, err)
	first, _ := s.preflightFixture(f)
	s.executeFixture(first, ExecuteOptions{})
	source, err := sql.Open("sqlite3", f.DBPath)
	must(t, err)
	_, err = source.Exec(`INSERT INTO memo (id,uid,creator_id,content) VALUES (103,'new-row',1,'A new memo')`)
	must(t, errors.Join(err, source.Close()))
	next, pre := s.preflightFixture(f)
	if pre.ExistingEntityCount == 0 {
		t.Fatal("missing mappings after source grew")
	}
	r := s.executeFixture(next, ExecuteOptions{})
	if c := r.Summary["notes"]; c.ImportedCount != 1 || c.SkippedIdempotentCount != 2 {
		t.Fatalf("growing source %+v", c)
	}
	s.eqCount("SELECT COUNT(*) FROM notes", 3)
}

func TestRollbackAndCancellation(t *testing.T) {
	f, err := mymemosgen.GenerateF4V0250(t.TempDir())
	must(t, err)
	for _, stage := range []string{StageAfterStaging, StageAfterDBWrites, StageAfterFilePublish, StageBeforeCommit} {
		t.Run(stage, func(t *testing.T) {
			s := setup(t)
			id, _ := s.preflightFixture(f)
			fault := errors.New("fault sentinel")
			s.FaultHook = func(current string) error {
				if current == stage {
					return fault
				}
				return nil
			}
			r, err := s.Execute(s.ctx, id, ExecuteOptions{})
			if !errors.Is(err, fault) {
				t.Fatalf("fault not propagated: %v", err)
			}
			want := StatusRolledBack
			if stage == StageAfterStaging {
				want = StatusFailed
			}
			if r == nil || r.Status != want {
				t.Fatalf("rollback report %+v", r)
			}
			assertRollback(s, id)
			s.FaultHook = nil
			retry, _ := s.preflightFixture(f)
			s.executeFixture(retry, ExecuteOptions{})
		})
	}
	t.Run("cancel while publishing", func(t *testing.T) {
		s := setup(t)
		id, _ := s.preflightFixture(f)
		reached, release := make(chan struct{}), make(chan struct{})
		s.FaultHook = func(stage string) error {
			if stage == StageAfterFilePublish {
				close(reached)
				<-release
			}
			return nil
		}
		done := make(chan error, 1)
		go func() { _, err := s.Execute(s.ctx, id, ExecuteOptions{}); done <- err }()
		<-reached
		s.mu.Lock()
		running := s.active[id]
		s.mu.Unlock()
		cancelled := make(chan error, 1)
		go func() { cancelled <- s.CancelOrCleanup(s.ctx, id) }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		// Wait until CancelOrCleanup reaches the running job, then release the fault hook.
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-timer.C:
				close(release)
				t.Fatal("cancel did not reach execution")
			case <-ticker.C:
				s.mu.Lock()
				pending := s.active[id] == running && running.ctx.Err() != nil
				s.mu.Unlock()
				if pending {
					close(release)
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Fatalf("cancelled execution: %v", err)
					}
					must(t, <-cancelled)
					job, err := s.GetJob(s.ctx, id)
					must(t, err)
					if job.Status != StatusCancelled {
						t.Fatalf("cancelled status %s", job.Status)
					}
					assertRollback(s, id)
					return
				}
			}
		}
	})
}

func assertRollback(s testService, id string) {
	s.t.Helper()
	for _, table := range []string{"notes", "attachments", "sync_change_log", "legacy_import_extensions", "import_entity_map"} {
		s.eqCount("SELECT count(*) FROM "+table, 0)
	}
	if _, err := os.Stat(s.jobPath(id)); !errors.Is(err, os.ErrNotExist) {
		s.t.Fatalf("staging remains: %v", err)
	}
	if _, err := os.Stat(s.attachmentsDir); err == nil {
		must(s.t, filepath.WalkDir(s.attachmentsDir, func(name string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				s.t.Errorf("published file remains: %s", name)
			}
			return err
		}))
	}
}

func TestInterruptedPublicationRecovery(t *testing.T) {
	s := setup(t)
	f, err := mymemosgen.GenerateF4V0250(t.TempDir())
	must(t, err)
	id, _ := s.preflightFixture(f)
	must(t, s.state(s.ctx, id, StatusRunning, "", false))
	root, err := s.openJob(id)
	must(t, err)
	blob, err := newID()
	must(t, err)
	rel := blob[:2] + "/" + blob + ".bin"
	must(t, root.MkdirAll(filepath.Join("staged_blobs", blob[:2]), 0700))
	must(t, writeNew(root, filepath.Join("staged_blobs", rel), strings.NewReader("interrupted bytes")))
	must(t, writeJSON(root, "published.json", []string{rel}))
	must(t, s.publishBlobs(s.ctx, root, id, []string{rel}))
	must(t, root.Close())
	must(t, s.Recover(s.ctx))
	must(t, s.Recover(s.ctx))
	assertRollback(s, id)
	raw, err := s.GetReportJSON(s.ctx, id)
	must(t, err)
	var r Report
	must(t, json.Unmarshal(raw, &r))
	if r.Status != StatusRolledBack || r.ErrorCode != "IMPORT_INTERRUPTED" {
		t.Fatalf("interruption report %+v", r)
	}
}

func TestInvalidSources(t *testing.T) {
	s := setup(t)
	fixtures, err := mymemosgen.GenerateF6EmptyAndEdge(t.TempDir())
	must(t, err)
	for _, bad := range []string{fixtures.ZeroBytesDBPath, fixtures.NotSQLiteDBPath} {
		id := s.job(ModeLocalPath)
		if _, err := s.SnapshotAndPreflight(s.ctx, id, LocalOptions{DBPath: bad}); !errors.Is(err, ErrInvalidSQLiteFile) {
			t.Fatalf("invalid header: %v", err)
		}
	}
	id, _ := s.preflightFixture(fixtures.LargePayloadDB)
	s.executeFixture(id, ExecuteOptions{})
	changed, _ := s.preflightFixture(fixtures.EmptySchemaDB)
	f, err := os.OpenFile(fixtures.EmptySchemaDB.DBPath, os.O_APPEND|os.O_WRONLY, 0600)
	must(t, err)
	_, err = io.WriteString(f, "source changed")
	must(t, err)
	must(t, f.Close())
	r, err := s.Execute(s.ctx, changed, ExecuteOptions{})
	if !errors.Is(err, ErrSourceChanged) || r.Source.SourceFilesVerifiedReadOnly {
		t.Fatalf("source change: %v %+v", err, r)
	}
}
