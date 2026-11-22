package attachments

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

// Fault-injection step names for S9 crash-consistency verification (TC-SEC-S09).
const (
	FaultAfterMarkTransition = "after_mark_transition"
	FaultAfterWriteTmp       = "after_write_tmp"
	FaultAfterVerify         = "after_verify"
	FaultAfterRename         = "after_rename"
	FaultAfterDBCommit       = "after_db_commit"
)

type EncryptionCountsDTO struct {
	Plain      int `json:"plain"`
	Encrypting int `json:"encrypting"`
	Encrypted  int `json:"encrypted"`
	Decrypting int `json:"decrypting"`
}

type EncryptionJobDTO struct {
	JobID               string     `json:"jobId"`
	TargetState         string     `json:"targetState"`
	TargetKeyVersion    uint32     `json:"targetKeyVersion"`
	Status              string     `json:"status"`
	TotalFiles          int        `json:"totalFiles"`
	ProcessedFiles      int        `json:"processedFiles"`
	FailedFiles         int        `json:"failedFiles"`
	FailedAttachmentIDs []string   `json:"failedAttachmentIds"`
	LastError           string     `json:"lastError"`
	StartedAt           time.Time  `json:"startedAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
	FinishedAt          *time.Time `json:"finishedAt"`
}

type StorageEncryptionStatusDTO struct {
	EncryptionEnabled bool                `json:"encryptionEnabled"`
	ActiveKeyVersion  uint32              `json:"activeKeyVersion"`
	Counts            EncryptionCountsDTO `json:"counts"`
	LatestJob         *EncryptionJobDTO   `json:"latestJob"`
}

// GetEncryptionStatus returns GET /api/v1/admin/storage/encryption status, counts, and latest job.
func (s *Service) GetEncryptionStatus(ctx context.Context) (*StorageEncryptionStatusDTO, error) {
	enabled, keyVer := s.currentEncryptionPolicy(ctx)
	var counts EncryptionCountsDTO
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT encryption_state, count(*) FROM attachments
		WHERE deleted_at_ms IS NULL AND storage_backend = 'LOCAL' AND blob_status = 'ready'
		GROUP BY encryption_state
	`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st string
		var cnt int
		if e := rows.Scan(&st, &cnt); e == nil {
			switch st {
			case "plain":
				counts.Plain = cnt
			case "encrypting":
				counts.Encrypting = cnt
			case "encrypted":
				counts.Encrypted = cnt
			case "decrypting":
				counts.Decrypting = cnt
			}
		}
	}
	_ = rows.Close()

	var latestJob *EncryptionJobDTO
	row := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, target_state, target_key_ver, status, total_files, processed_files, failed_files, last_error, started_at_ms, updated_at_ms, finished_at_ms
		FROM attachment_encryption_jobs ORDER BY started_at_ms DESC LIMIT 1
	`)
	if j, err := scanEncryptionJob(row); err == nil {
		latestJob = j
	}
	return &StorageEncryptionStatusDTO{
		EncryptionEnabled: enabled,
		ActiveKeyVersion:  keyVer,
		Counts:            counts,
		LatestJob:         latestJob,
	}, nil
}

// GetEncryptionJob returns a single attachment_encryption_jobs row.
func (s *Service) GetEncryptionJob(ctx context.Context, jobID string) (*EncryptionJobDTO, error) {
	row := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, target_state, target_key_ver, status, total_files, processed_files, failed_files, last_error, started_at_ms, updated_at_ms, finished_at_ms
		FROM attachment_encryption_jobs WHERE id = ?
	`, jobID)
	j, err := scanEncryptionJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	return j, err
}

// SubscribeJobEvents subscribes to live progress updates for a running encryption job.
func (s *Service) SubscribeJobEvents(jobID string) (<-chan EncryptionJobDTO, func()) {
	ch := make(chan EncryptionJobDTO, 32)
	s.jobSubsMu.Lock()
	if s.jobSubs[jobID] == nil {
		s.jobSubs[jobID] = make(map[chan EncryptionJobDTO]struct{})
	}
	s.jobSubs[jobID][ch] = struct{}{}
	s.jobSubsMu.Unlock()

	return ch, func() {
		s.jobSubsMu.Lock()
		if set, ok := s.jobSubs[jobID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(s.jobSubs, jobID)
			}
		}
		s.jobSubsMu.Unlock()
		close(ch)
	}
}

func (s *Service) publishJobEvent(job EncryptionJobDTO) {
	s.jobSubsMu.RLock()
	defer s.jobSubsMu.RUnlock()
	for ch := range s.jobSubs[job.JobID] {
		select {
		case ch <- job:
		default:
		}
	}
}

// ToggleEncryption validates admin password, checks global job mutex (with attachment_encryption_jobs & import_jobs),
// updates attachment_policy.encryption_enabled, and launches the S9 background conversion job.
func (s *Service) ToggleEncryption(ctx context.Context, adminUserID string, enable bool, confirmPassword string) (*EncryptionJobDTO, error) {
	if s.authSvc != nil {
		if err := s.authSvc.VerifyUserPassword(ctx, adminUserID, confirmPassword); err != nil {
			return nil, err
		}
	}
	return s.startOrResumeEncryptionJob(ctx, adminUserID, enable, "")
}

// RetryEncryptionJob resumes a paused or failed encryption job over remaining unconverted files (S9).
func (s *Service) RetryEncryptionJob(ctx context.Context, adminUserID, jobID string) (*EncryptionJobDTO, error) {
	existing, err := s.GetEncryptionJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if existing.Status == "running" {
		return nil, ErrOperationInProgress
	}
	enable := existing.TargetState == "encrypted"
	return s.startOrResumeEncryptionJob(ctx, adminUserID, enable, jobID)
}

func (s *Service) startOrResumeEncryptionJob(ctx context.Context, adminUserID string, enable bool, resumeJobID string) (*EncryptionJobDTO, error) {
	targetState := "plain"
	if enable {
		targetState = "encrypted"
	}
	_, keyVer := s.currentEncryptionPolicy(ctx)
	nowMs := s.clock.Now().UnixMilli()
	jobID := resumeJobID
	if jobID == "" {
		jobID = auth.NewUUIDv7()
	}

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		// Global mutual exclusion (TC-SEC-S09-D): reject if ANY encryption or import job is running.
		var runningEnc, runningImp int
		if e := conn.QueryRowContext(ctx, `SELECT count(*) FROM attachment_encryption_jobs WHERE status = 'running'`).Scan(&runningEnc); e != nil {
			return e
		}
		if e := conn.QueryRowContext(ctx, `SELECT count(*) FROM import_jobs WHERE status = 'running'`).Scan(&runningImp); e != nil {
			return e
		}
		if runningEnc > 0 || runningImp > 0 {
			return ErrOperationInProgress
		}

		// Persist new global policy immediately so NEW uploads honor targetState right away.
		policy := map[string]any{
			"encryption_enabled": enable,
			"active_key_version": keyVer,
			"upload_limit_bytes": int64(31457280),
			"chunk_size_bytes":   int(mrypto.DefaultChunkSize),
		}
		var existingPolicy string
		if conn.QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key = 'attachment_policy'`).Scan(&existingPolicy) == nil && existingPolicy != "" {
			_ = json.Unmarshal([]byte(existingPolicy), &policy)
			policy["encryption_enabled"] = enable
			policy["active_key_version"] = keyVer
		}
		pBytes, _ := json.Marshal(policy)
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO instance_settings (key, value_json, updated_by, updated_at_ms)
			VALUES ('attachment_policy', ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_by = excluded.updated_by, updated_at_ms = excluded.updated_at_ms
		`, string(pBytes), adminUserID, nowMs); e != nil {
			return e
		}

		var total int
		if e := conn.QueryRowContext(ctx, `
			SELECT count(*) FROM attachments
			WHERE deleted_at_ms IS NULL AND storage_backend = 'LOCAL' AND blob_status = 'ready' AND encryption_state <> ?
		`, targetState).Scan(&total); e != nil {
			return e
		}

		if resumeJobID == "" {
			_, e := conn.ExecContext(ctx, `
				INSERT INTO attachment_encryption_jobs (id, target_state, target_key_ver, status, total_files, processed_files, failed_files, last_error, started_by, started_at_ms, updated_at_ms)
				VALUES (?, ?, ?, 'running', ?, 0, 0, '', ?, ?, ?)
			`, jobID, targetState, int(keyVer), total, adminUserID, nowMs, nowMs)
			return e
		}
		_, e := conn.ExecContext(ctx, `
			UPDATE attachment_encryption_jobs
			SET status = 'running', total_files = processed_files + ?, failed_files = 0, last_error = '', updated_at_ms = ?, finished_at_ms = NULL
			WHERE id = ?
		`, total, nowMs, jobID)
		return e
	})
	if err != nil {
		return nil, err
	}

	// Purge plaintext thumbnails immediately when enabling encryption (TC-SEC-S11-A).
	if enable {
		s.purgeAllPlainThumbnails()
	}

	job, err := s.GetEncryptionJob(ctx, jobID)
	if err != nil {
		return nil, err
	}

	s.jobWG.Add(1)
	go func() {
		defer s.jobWG.Done()
		s.runEncryptionWorker(context.Background(), jobID, targetState, keyVer)
	}()
	return job, nil
}

func (s *Service) runEncryptionWorker(ctx context.Context, jobID, targetState string, targetKeyVer uint32) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id FROM attachments
		WHERE deleted_at_ms IS NULL AND storage_backend = 'LOCAL' AND blob_status = 'ready' AND encryption_state <> ?
		ORDER BY created_at_ms ASC
	`, targetState)
	if err != nil {
		s.finishJob(ctx, jobID, "failed", 0, 1, err.Error())
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if e := rows.Scan(&id); e == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()

	var processedInc, failedInc int
	var lastErr string
	for _, attID := range ids {
		if err := s.convertSingleAttachmentS9(ctx, attID, targetState, targetKeyVer); err != nil {
			failedInc++
			lastErr = fmt.Sprintf("attachment %s: %v", attID, err)
			s.updateJobProgress(ctx, jobID, 0, 1, lastErr)
			continue
		}
		processedInc++
		s.updateJobProgress(ctx, jobID, 1, 0, "")
	}

	finalStatus := "completed"
	if failedInc > 0 {
		finalStatus = "paused"
	}
	if targetState == "encrypted" {
		s.purgeAllPlainThumbnails()
	}
	s.finishJob(ctx, jobID, finalStatus, 0, 0, lastErr)
	_ = processedInc
}

// convertSingleAttachmentS9 executes the exact frozen S9 atomic state transition:
// 1) Mark encrypting/decrypting (original file untouched; readers keep serving original)
// 2) Write .tmp + fsync
// 3) Trial-decrypt / hash verify plain_sha256
// 4) Atomic rename + fsync(parent_dir)
// 5) SQLite BEGIN IMMEDIATE + COMMIT
// 6) Delete old source file ONLY after COMMIT
func (s *Service) convertSingleAttachmentS9(ctx context.Context, attID, targetState string, targetKeyVer uint32) error {
	st, err := s.loadStoredAttachment(ctx, attID)
	if err != nil {
		return err
	}
	if st.dto.DeletedAt != nil || st.dto.EncryptionState == targetState {
		return nil
	}

	toEncrypted := targetState == "encrypted"
	origState := "plain"
	transState := "encrypting"
	if !toEncrypted {
		origState = "encrypted"
		transState = "decrypting"
	}
	if st.dto.EncryptionState == transState {
		// Resuming from an interrupted transition: origState is the source file's format on disk.
	}

	srcPath, err := s.resolveSafeBlobPath(st.storagePath)
	if err != nil {
		return err
	}
	destRel := s.blobRelPath(attID, toEncrypted)
	destPath, err := s.resolveSafeBlobPath(destRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return err
	}

	nowMs := s.clock.Now().UnixMilli()

	// Step 1: Mark transitional state (encrypting/decrypting) while keeping source file intact.
	if st.dto.EncryptionState != transState {
		if err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
			_, e := conn.ExecContext(ctx, `
				UPDATE attachments SET encryption_state = ?, updated_at_ms = ? WHERE id = ? AND deleted_at_ms IS NULL
			`, transState, nowMs, attID)
			return e
		}); err != nil {
			return err
		}
	}
	if err := s.triggerFault(FaultAfterMarkTransition, attID); err != nil {
		return err
	}

	// Step 2: Stream-convert source -> .tmp + fsync + close.
	tmpPath := filepath.Join(s.tmpDir, fmt.Sprintf("%s.%s.tmp", attID, targetState))
	_ = os.Remove(tmpPath)
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open source blob: %w", err)
	}
	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = srcFile.Close()
		return fmt.Errorf("create tmp blob: %w", err)
	}

	var meta mrypto.ChunkMeta
	var newEncSize any
	var newNoncePrefix []byte
	var newKeyVer uint32

	if toEncrypted {
		meta, err = mrypto.NewChunkMeta(attID, st.dto.OwnerID, targetKeyVer)
		if err != nil {
			_ = srcFile.Close()
			_ = tmpFile.Close()
			return err
		}
		pSize, eSize, pSHA, encErr := mrypto.EncryptStream(tmpFile, srcFile, meta, s.keys.KEKAttach)
		_ = srcFile.Close()
		if encErr != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("encrypt stream: %w", encErr)
		}
		if pSize != st.dto.PlainSizeBytes || !strings.EqualFold(pSHA, st.dto.PlainSHA256) {
			_ = tmpFile.Close()
			return fmt.Errorf("%w: source size/sha mismatch", ErrChecksumMismatch)
		}
		newEncSize = eSize
		newNoncePrefix = append([]byte(nil), meta.NoncePrefix[:]...)
		newKeyVer = targetKeyVer
	} else {
		if len(st.noncePrefix) != mrypto.NoncePrefixSize {
			_ = srcFile.Close()
			_ = tmpFile.Close()
			return mrypto.ErrChunkAuthFailed
		}
		var prefix [mrypto.NoncePrefixSize]byte
		copy(prefix[:], st.noncePrefix)
		decMeta := mrypto.ChunkMeta{
			AttachmentID: attID,
			OwnerID:      st.dto.OwnerID,
			KeyVersion:   st.dto.KeyVersion,
			NoncePrefix:  prefix,
			ChunkSize:    st.chunkSize,
		}
		pSHA, decErr := mrypto.DecryptStream(tmpFile, srcFile, decMeta, st.dto.PlainSizeBytes, s.keys.KEKAttach)
		_ = srcFile.Close()
		if decErr != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("decrypt stream: %w", decErr)
		}
		if !strings.EqualFold(pSHA, st.dto.PlainSHA256) {
			_ = tmpFile.Close()
			return fmt.Errorf("%w: decrypted sha mismatch", ErrChecksumMismatch)
		}
		newEncSize = nil
		newNoncePrefix = nil
		newKeyVer = 0
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := s.triggerFault(FaultAfterWriteTmp, attID); err != nil {
		return err
	}

	// Step 3: Trial-decrypt / hash-verify .tmp BEFORE rename (Fail-Closed).
	if toEncrypted {
		verifyFile, err := os.Open(tmpPath)
		if err != nil {
			return err
		}
		verifySHA, vErr := mrypto.DecryptStream(io.Discard, verifyFile, meta, st.dto.PlainSizeBytes, s.keys.KEKAttach)
		_ = verifyFile.Close()
		if vErr != nil {
			return fmt.Errorf("trial-decrypt verification failed: %w", vErr)
		}
		if !strings.EqualFold(verifySHA, st.dto.PlainSHA256) {
			return fmt.Errorf("%w: trial-decrypt sha mismatch", ErrChecksumMismatch)
		}
	} else {
		verifyFile, err := os.Open(tmpPath)
		if err != nil {
			return err
		}
		h := sha256.New()
		n, cErr := io.Copy(h, verifyFile)
		_ = verifyFile.Close()
		if cErr != nil || n != st.dto.PlainSizeBytes || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), st.dto.PlainSHA256) {
			return fmt.Errorf("%w: plaintext tmp verification failed", ErrChecksumMismatch)
		}
	}
	if err := s.triggerFault(FaultAfterVerify, attID); err != nil {
		return err
	}

	// Step 4: Atomic rename + fsync(parent_dir). Note destPath has a different extension from srcPath,
	// so srcPath remains untouched and readable if a crash occurs before Step 5 COMMIT!
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("atomic rename blob: %w", err)
	}
	_ = syncDir(filepath.Dir(destPath))
	if err := s.triggerFault(FaultAfterRename, attID); err != nil {
		// Clean up orphan destPath since DB has not committed yet; source file stays intact!
		_ = os.Remove(destPath)
		return err
	}

	// Step 5: SQLite BEGIN IMMEDIATE + COMMIT.
	commitMs := s.clock.Now().UnixMilli()
	var seq, newRev int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		newRev = st.dto.Revision + 1
		res, e := conn.ExecContext(ctx, `
			UPDATE attachments
			SET encryption_state = ?, storage_path = ?, key_version = ?, nonce_prefix = ?, enc_size_bytes = ?, revision = ?, updated_at_ms = ?
			WHERE id = ? AND deleted_at_ms IS NULL
		`, targetState, destRel, int(newKeyVer), newNoncePrefix, newEncSize, newRev, commitMs, attID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return auth.ErrNotFound
		}
		seq, e = msync.AppendChangeTx(ctx, conn, st.dto.OwnerID, "attachment", attID, "UPSERT", newRev, commitMs)
		return e
	})
	if err != nil {
		_ = os.Remove(destPath)
		return err
	}

	if err := s.triggerFault(FaultAfterDBCommit, attID); err != nil {
		// DB already committed pointing to destPath; old source file will simply be cleaned on next pass or remain unused,
		// and attachment is ALREADY readable from destPath without corruption!
		return err
	}

	// Step 6: Delete old source file ONLY AFTER SQLite COMMIT succeeds.
	if srcPath != destPath {
		_ = os.Remove(srcPath)
	}
	if toEncrypted {
		_ = os.Remove(filepath.Join(s.thumbsDir, attID+".thumb"))
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(st.dto.OwnerID, seq, "attachment", attID, "UPSERT", newRev, commitMs)
	}
	_ = origState
	return nil
}

func (s *Service) triggerFault(step, attID string) error {
	if s.FaultHook != nil {
		return s.FaultHook(step, attID)
	}
	return nil
}

func (s *Service) updateJobProgress(ctx context.Context, jobID string, procDelta, failDelta int, lastErr string) {
	nowMs := s.clock.Now().UnixMilli()
	_ = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			UPDATE attachment_encryption_jobs
			SET processed_files = processed_files + ?, failed_files = failed_files + ?,
			    last_error = CASE WHEN ? <> '' THEN ? ELSE last_error END,
			    updated_at_ms = ?
			WHERE id = ?
		`, procDelta, failDelta, lastErr, lastErr, nowMs, jobID)
		return e
	})
	if j, err := s.GetEncryptionJob(ctx, jobID); err == nil {
		s.publishJobEvent(*j)
	}
}

func (s *Service) finishJob(ctx context.Context, jobID, status string, procDelta, failDelta int, lastErr string) {
	nowMs := s.clock.Now().UnixMilli()
	_ = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			UPDATE attachment_encryption_jobs
			SET status = ?, processed_files = processed_files + ?, failed_files = failed_files + ?,
			    last_error = CASE WHEN ? <> '' THEN ? ELSE last_error END,
			    updated_at_ms = ?, finished_at_ms = ?
			WHERE id = ?
		`, status, procDelta, failDelta, lastErr, lastErr, nowMs, nowMs, jobID)
		return e
	})
	if j, err := s.GetEncryptionJob(ctx, jobID); err == nil {
		s.publishJobEvent(*j)
	}
}

func (s *Service) purgeAllPlainThumbnails() {
	entries, err := os.ReadDir(s.thumbsDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(s.thumbsDir, e.Name()))
	}
}

func scanEncryptionJob(sc rowScanner) (*EncryptionJobDTO, error) {
	var j EncryptionJobDTO
	var keyVer int
	var startedMs, updatedMs int64
	var finishedMs sql.NullInt64
	if err := sc.Scan(
		&j.JobID, &j.TargetState, &keyVer, &j.Status, &j.TotalFiles, &j.ProcessedFiles, &j.FailedFiles,
		&j.LastError, &startedMs, &updatedMs, &finishedMs,
	); err != nil {
		return nil, err
	}
	j.TargetKeyVersion = uint32(keyVer)
	j.FailedAttachmentIDs = []string{}
	j.StartedAt = time.UnixMilli(startedMs).UTC()
	j.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	if finishedMs.Valid {
		t := time.UnixMilli(finishedMs.Int64).UTC()
		j.FinishedAt = &t
	}
	return &j, nil
}
