package migration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func normalizeOptions(opts ExecuteOptions) (ExecuteOptions, error) {
	switch opts.AccountMapping {
	case "", MapToAdmin, "merge_to_admin":
		opts.AccountMapping = MapToAdmin
	case CreateLockedUsers, "create_locked_user":
		opts.AccountMapping = CreateLockedUsers
	default:
		return opts, ErrInvalidRequest
	}
	switch opts.SharePolicy {
	case "":
		opts.SharePolicy = DisableAllShares
	case DisableAllShares, PreserveActiveShares:
	default:
		return opts, ErrInvalidRequest
	}
	for _, policy := range []string{opts.ConflictPolicy, opts.DuplicatePolicy} {
		if policy != "" && policy != SkipExisting && policy != "skip-existing" {
			return opts, ErrInvalidRequest
		}
	}
	opts.ConflictPolicy, opts.DuplicatePolicy = SkipExisting, SkipExisting
	opts.UserMappings = slices.Clone(opts.UserMappings)
	seen := map[int64]bool{}
	for i := range opts.UserMappings {
		u := &opts.UserMappings[i]
		if seen[u.LegacyUserID] {
			return opts, ErrInvalidRequest
		}
		seen[u.LegacyUserID] = true
		switch u.TargetMode {
		case MapToAdmin, "merge_to_admin":
			u.TargetMode = MapToAdmin
		case CreateLockedUsers, "create_locked_user":
			if u.TargetUserID != "" {
				return opts, ErrInvalidRequest
			}
			u.TargetMode = CreateLockedUsers
		default:
			return opts, ErrInvalidRequest
		}
	}
	return opts, nil
}

func (s *Service) markRunning(ctx context.Context, job *Job, opts ExecuteOptions) error {
	cfg, err := jsonText(jobConfig{Mode: job.Mode, Execute: &opts})
	if err != nil {
		return err
	}
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if err := requireAdmin(ctx, conn, job.InitiatedBy); err != nil {
			return err
		}
		var running bool
		err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM import_jobs WHERE status='running')
			OR EXISTS(SELECT 1 FROM attachment_encryption_jobs WHERE status='running')`).Scan(&running)
		if err != nil {
			return err
		}
		if running {
			return ErrOperationInProgress
		}
		res, err := conn.ExecContext(ctx, `UPDATE import_jobs SET status='running',account_policy_json=?,share_policy=?,updated_at_ms=?,error_message=''
			WHERE id=? AND status='preflight_ok'`, cfg, opts.SharePolicy, s.now().UnixMilli(), job.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return ErrInvalidState
		}
		return err
	})
}

type preparedExecution struct {
	opCtx  context.Context
	finish func()
	job    *Job
	opts   ExecuteOptions
}

func (s *Service) prepareExecute(ctx context.Context, jobID string, opts ExecuteOptions) (*preparedExecution, error) {
	opts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	opCtx, finish, err := s.start(ctx, jobID)
	if err != nil {
		return nil, err
	}
	job, err := s.GetJob(opCtx, jobID)
	if err != nil {
		finish()
		return nil, err
	}
	if job.Status != StatusPreflightOK || job.Preflight == nil {
		finish()
		return nil, ErrInvalidState
	}
	if job.Preflight.WalMissingWarning && !opts.AcknowledgeWalWarning {
		finish()
		return nil, ErrWALAcknowledgement
	}
	for _, mapping := range opts.UserMappings {
		if mapping.TargetUserID != "" {
			if err := requireAdmin(opCtx, s.store.Reader(), mapping.TargetUserID); err != nil {
				finish()
				if errors.Is(err, ErrForbidden) {
					return nil, ErrInvalidRequest
				}
				return nil, err
			}
		}
		if !slices.ContainsFunc(job.Preflight.Users, func(u LegacyUser) bool { return u.ID == mapping.LegacyUserID }) {
			finish()
			return nil, ErrInvalidRequest
		}
	}
	if err := s.markRunning(opCtx, job, opts); err != nil {
		finish()
		return nil, err
	}
	s.progress(jobID, StatusRunning, "staging", "attachments", 5)
	return &preparedExecution{opCtx: opCtx, finish: finish, job: job, opts: opts}, nil
}

func (s *Service) runPreparedExecute(prep *preparedExecution) (*Report, error) {
	defer prep.finish()
	ctx, job, opts := prep.opCtx, prep.job, prep.opts
	jobID := job.ID

	report := newReport(jobID, s.now(), job.Preflight.Source)
	report.Source.WalMissingWarningAcknowledged = job.Preflight.WalMissingWarning && opts.AcknowledgeWalWarning
	report.Warnings = slices.Clone(job.Preflight.Warnings)
	enteredTx := false
	hints, err := s.execute(ctx, job, opts, report, &enteredTx)
	if err != nil {
		// A failed COMMIT can be ambiguous. The committed job row determines file ownership.
		current, readErr := s.GetJob(context.WithoutCancel(ctx), jobID)
		if readErr != nil {
			return nil, errors.Join(err, readErr)
		}
		if current.Status == StatusCompleted {
			cleanErr := s.cleanPublication(jobID, true)
			s.progress(jobID, StatusCompleted, "completed", "", 100)
			return report, cleanErr
		}
		terminal := StatusFailed
		if enteredTx {
			terminal = StatusRolledBack
		}
		if ctx.Err() != nil {
			terminal = StatusCancelled
			err = errors.Join(err, ctx.Err())
		}
		cause := errorCode(err, "IMPORT_EXECUTION_FAILED")
		failed := newReport(jobID, report.StartedAt, report.Source)
		failed.Status, failed.ErrorCode, failed.CompletedAt = terminal, cause, s.now()
		failed.Warnings = slices.Clone(job.Preflight.Warnings)
		cleanErr := s.cleanPublication(jobID, false)
		saveErr := s.saveResult(context.WithoutCancel(ctx), jobID, failed, nil, job.SourceFingerprint, true)
		s.progress(jobID, terminal, string(terminal), "", 100)
		return failed, errors.Join(err, cleanErr, saveErr)
	}
	cleanErr := s.cleanPublication(jobID, true)
	for owner, hint := range hints {
		s.hub.Publish(owner, hint)
	}
	s.progress(jobID, StatusCompleted, "completed", "", 100)
	return report, cleanErr
}

// Execute runs the import synchronously.
func (s *Service) Execute(ctx context.Context, jobID string, opts ExecuteOptions) (*Report, error) {
	prep, err := s.prepareExecute(ctx, jobID, opts)
	if err != nil {
		return nil, err
	}
	return s.runPreparedExecute(prep)
}

// StartExecute validates preconditions, atomically transitions the job to running,
// and launches the import asynchronously for HTTP 202 Accepted handlers.
func (s *Service) StartExecute(ctx context.Context, jobID string, opts ExecuteOptions) (*Job, error) {
	prep, err := s.prepareExecute(context.Background(), jobID, opts)
	if err != nil {
		return nil, err
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		prep.finish()
		return nil, err
	}
	s.execWG.Add(1)
	go func() {
		defer s.execWG.Done()
		_, _ = s.runPreparedExecute(prep)
	}()
	return job, nil
}

func (s *Service) execute(ctx context.Context, job *Job, opts ExecuteOptions, report *Report, enteredTx *bool) (_ map[string]msync.SyncHint, executionErr error) {
	root, err := s.openJob(job.ID)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var info snapshotInfo
	if err := readJSON(root, "source.json", &info); err != nil {
		return nil, err
	}
	defer func() {
		if executionErr == nil {
			return
		}
		// Capture actual source hashes after rollback or cancellation as well.
		_ = refreshSource(context.WithoutCancel(ctx), root, &info)
		report.Source = info.sourceReport(job.SourceKind, job.SchemaVersion)
		report.Source.WalMissingWarningAcknowledged = job.Preflight.WalMissingWarning && opts.AcknowledgeWalWarning
	}()
	if err := refreshSource(ctx, root, &info); err != nil {
		return nil, err
	}
	legacy, err := openSnapshot(ctx, root)
	if err != nil {
		return nil, err
	}
	defer legacy.Close()
	sc, err := inspect(ctx, legacy, info.Before[FileDB])
	if err != nil {
		return nil, err
	}
	if sc.fingerprint != job.SourceFingerprint && !slices.Contains(sc.fingerprintPrefixes, job.SourceFingerprint) {
		return nil, ErrSourceChanged
	}
	sc.fingerprint = job.SourceFingerprint
	graph, err := buildMemoIndex(ctx, legacy, sc)
	if err != nil {
		return nil, err
	}
	users, err := planUsers(ctx, s.store.Reader(), legacy, sc, job, opts)
	if err != nil {
		return nil, err
	}
	policy, err := s.attachmentPolicy(ctx)
	if err != nil {
		return nil, err
	}
	plans, files, err := s.stageAttachments(ctx, root, legacy, sc, graph, info, job, users, policy)
	if err != nil {
		return nil, stageError("stage attachments", err)
	}
	if err := writeJSON(root, "published.json", files); err != nil {
		return nil, err
	}
	if err := s.fault(StageAfterStaging); err != nil {
		return nil, err
	}
	s.progress(job.ID, StatusRunning, "importing", "", 35)
	m := &importer{ctx: ctx, legacy: legacy, schema: sc, job: job, opts: opts, report: report, now: report.StartedAt.UnixMilli(),
		graph: graph, users: users, memos: make(map[int64]memoTarget), blobs: plans,
		hints: make(map[string]msync.SyncHint), warnings: make(map[string]int), importedNotes: make(map[mapped]string),
		extensionFields: make(map[extensionField]int)}
	m.progress = func(entity string, percent int) { s.progress(job.ID, StatusRunning, "importing", entity, percent) }
	if job.Preflight.WalMissingWarning {
		m.warnings[WarningWALMissing] = 1
	}
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		*enteredTx = true
		m.conn = conn
		if err := m.run(); err != nil {
			return stageError("write entities", err)
		}
		if err := m.verify(); err != nil {
			return stageError("verify target", err)
		}
		if err := s.fault(StageAfterDBWrites); err != nil {
			return err
		}
		s.progress(job.ID, StatusRunning, "publishing", "attachments", 85)
		if err := s.publishBlobs(ctx, root, job.ID, files); err != nil {
			return err
		}
		if err := s.fault(StageAfterFilePublish); err != nil {
			return err
		}
		if err := s.fault(StageBeforeCommit); err != nil {
			return err
		}
		if err := refreshSource(ctx, root, &info); err != nil {
			return err
		}
		report.Source = info.sourceReport(job.SourceKind, job.SchemaVersion)
		report.Source.WalMissingWarningAcknowledged = job.Preflight.WalMissingWarning && opts.AcknowledgeWalWarning
		report.Status, report.CompletedAt = StatusCompleted, s.now()
		report.Warnings = []Warning{}
		for _, name := range sortedKeys(m.warnings) {
			report.Warnings = append(report.Warnings, newWarning(name, m.warnings[name]))
		}
		m.reportExtensions()
		secrets := report.SecurityActions.RedactedExternalSecrets
		slices.Sort(secrets)
		report.SecurityActions.RedactedExternalSecrets = slices.Compact(secrets)
		if err := s.persistResult(ctx, conn, job.ID, report, nil, sc.fingerprint, true); err != nil {
			return err
		}
		return ctx.Err()
	})
	return m.hints, err
}

func (m *importer) reportExtensions() {
	fields := make([]extensionField, 0, len(m.extensionFields))
	for field := range m.extensionFields {
		fields = append(fields, field)
	}
	slices.SortFunc(fields, func(a, b extensionField) int {
		if c := strings.Compare(a.table, b.table); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	ext := &m.report.ExtensionsArchived
	for _, field := range fields {
		// The archive keeps exact identifiers. The report only displays ordinary schema names.
		if !reportIdentifier(field.table) || (field.name != "" && !reportIdentifier(field.name)) {
			continue
		}
		n := m.extensionFields[field]
		switch field.kind {
		case "unknown_table":
			ext.UnknownTables = append(ext.UnknownTables, ExtensionTableCount{field.table, n})
		case "unknown_column":
			ext.UnknownColumns = append(ext.UnknownColumns, ExtensionColumnCount{field.table, field.name, n})
		case "unknown_json_keys":
			ext.UnknownPayloadKeys = append(ext.UnknownPayloadKeys, ExtensionPayloadCount{field.table, field.name, n})
		}
	}
}

func reportIdentifier(s string) bool {
	key := normalizeKey(s)
	if len(s) == 0 || len(s) > 64 || secretName(s) || strings.Contains(key, "secret") || strings.Contains(key, "token") || strings.Contains(key, "credential") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func (s *Service) fault(stage string) error {
	if s.FaultHook == nil {
		return nil
	}
	return s.FaultHook(stage)
}

func (m *importer) verify() error {
	for _, c := range m.report.Summary {
		if c.SourceCount != c.ImportedCount+c.SkippedIdempotentCount+c.QuarantinedOrphanCount {
			return errors.New("migration counts do not reconcile")
		}
	}
	v := &m.report.IntegrityVerification
	for target, expected := range m.importedNotes {
		var content string
		query := `SELECT content_md FROM notes WHERE id=?`
		if target.table == "note_comments" {
			query = `SELECT content_md FROM note_comments WHERE id=?`
		}
		if err := m.conn.QueryRowContext(m.ctx, query, target.id).Scan(&content); err != nil {
			return err
		}
		v.ContentHashSampleCount++
		if shaBytes([]byte(content)) != expected {
			return errors.New("migrated note checksum mismatch")
		}
		v.ContentHashMatchedCount++
	}
	if err := checkIntegrity(m.ctx, m.conn); err != nil {
		return err
	}
	v.TargetIntegrityCheck = "ok"
	rows, err := m.conn.QueryContext(m.ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		v.TargetForeignKeyCheckViolations++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if v.TargetForeignKeyCheckViolations != 0 {
		return errors.New("target foreign key violations")
	}
	return nil
}

func publicationPaths(jobID, rel string) (string, string, error) {
	filename := filepath.Base(filepath.FromSlash(rel))
	ext := filepath.Ext(filename)
	id := strings.TrimSuffix(filename, ext)
	value, err := uuid.Parse(id)
	if err != nil || value.String() != id || (ext != ".bin" && ext != ".mokkienc") || rel != id[:2]+"/"+filename {
		return "", "", ErrUnsafePath
	}
	dest := filepath.FromSlash(rel)
	temp := filepath.Join(filepath.Dir(dest), ".import_"+jobID+"_"+filename)
	return dest, temp, nil
}

// Record the plan before publishing. A temporary hard link lets recovery prove which files belong to this job.
func (s *Service) publishBlobs(ctx context.Context, root *os.Root, jobID string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	final, err := openPrivateDir(s.attachmentsDir, ".")
	if err != nil {
		return err
	}
	defer final.Close()
	dirs := map[string]bool{}
	for _, rel := range files {
		dest, temp, err := publicationPaths(jobID, rel)
		if err != nil {
			return err
		}
		dir := filepath.Dir(dest)
		if !dirs[dir] {
			if err := final.MkdirAll(dir, 0700); err != nil {
				return err
			}
			if err := checkComponents(final.Name(), filepath.Join(final.Name(), dir)); err != nil {
				return err
			}
			dirs[dir] = true
		}
		f, err := root.Open(filepath.Join("staged_blobs", dest))
		if err != nil {
			return err
		}
		if err := errors.Join(writeNew(final, temp, contextReader{ctx, f}), f.Close()); err != nil {
			return err
		}
		if err := safeLink(final, temp, dest); err != nil {
			return err
		}
	}
	for dir := range dirs {
		if err := syncDirectory(final, dir); err != nil {
			return err
		}
	}
	return syncDirectory(final, ".")
}

func (s *Service) cleanPublication(jobID string, committed bool) error {
	root, err := os.OpenRoot(s.jobPath(jobID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []string
	err = readJSON(root, "published.json", &files)
	err = errors.Join(err, root.Close())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(files) > 0 {
		final, err := os.OpenRoot(s.attachmentsDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if final != nil {
			err = cleanupLinks(final, jobID, files, committed)
			if err := errors.Join(err, final.Close()); err != nil {
				return err
			}
		} else if committed {
			return err
		}
	}
	return s.removeJob(jobID)
}

func cleanupLinks(final *os.Root, jobID string, files []string, committed bool) error {
	for _, rel := range files {
		dest, temp, err := publicationPaths(jobID, rel)
		if err != nil {
			return err
		}
		temporary, err := final.Lstat(temp)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !temporary.Mode().IsRegular() {
			return ErrUnsafePath
		}
		if !committed {
			entry, err := final.Lstat(dest)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if entry != nil && (os.SameFile(entry, temporary) || sameBlobContent(final, dest, temp, entry, temporary)) {
				if err := final.Remove(dest); err != nil {
					return err
				}
			}
		}
		if err := final.Remove(temp); err != nil {
			return err
		}
		if err := syncDirectory(final, filepath.Dir(dest)); err != nil {
			return err
		}
	}
	return nil
}

func sameBlobContent(root *os.Root, a, b string, infoA, infoB os.FileInfo) bool {
	if !infoA.Mode().IsRegular() || !infoB.Mode().IsRegular() || infoA.Size() != infoB.Size() {
		return false
	}
	fa, err := root.Open(a)
	if err != nil {
		return false
	}
	sumA, err := fileDigest(context.Background(), fa)
	if err != nil {
		return false
	}
	fb, err := root.Open(b)
	if err != nil {
		return false
	}
	sumB, err := fileDigest(context.Background(), fb)
	if err != nil {
		return false
	}
	return sumA == sumB
}

// Recover cleans interrupted executions and completed job residue. Call it with no active job workers.
func (s *Service) Recover(ctx context.Context) error {
	rows, err := s.store.Reader().QueryContext(ctx, `SELECT id FROM import_jobs
		WHERE status IN ('running','completed','failed','rolled_back','cancelled') ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		failures = append(failures, s.recoverJob(ctx, id))
	}
	return errors.Join(failures...)
}

func (s *Service) recoverJob(ctx context.Context, id string) error {
	ctx, finish, err := s.start(ctx, id)
	if err != nil {
		return err
	}
	defer finish()
	job, err := s.GetJob(ctx, id)
	if err != nil {
		return err
	}
	if err := s.cleanPublication(id, job.Status == StatusCompleted); err != nil {
		return err
	}
	if job.Status != StatusRunning {
		return nil
	}
	source := SourceReport{DetectedProduct: job.SourceKind, DetectedSchemaVersion: job.SchemaVersion}
	if job.Preflight != nil {
		source = job.Preflight.Source
	}
	source.SourceFilesVerifiedReadOnly = false
	report := newReport(id, job.UpdatedAt, source)
	report.Status, report.ErrorCode, report.CompletedAt = StatusRolledBack, "IMPORT_INTERRUPTED", s.now()
	return s.saveResult(ctx, id, report, nil, job.SourceFingerprint, true)
}
