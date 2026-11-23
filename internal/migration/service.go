package migration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

// Service requires a migrated target Store. Run Recover at startup before serving migration requests.
// The HTTP caller must authenticate administrators for methods that take only a job ID.
type Service struct {
	store                   *db.Store
	keys                    *crypto.UnlockedKeys
	hub                     *msync.Hub
	dataDir, attachmentsDir string
	clock                   func() time.Time

	// FaultHook is an optional test hook. Configure it before starting operations.
	FaultHook func(stage string) error

	mu     sync.Mutex
	active map[string]*operation
	subs   map[string]map[chan Progress]struct{}
	execWG sync.WaitGroup
}

// Wait blocks until all asynchronously started StartExecute workers complete.
func (s *Service) Wait() {
	s.execWG.Wait()
}

type operation struct {
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	progress Progress
}

type jobConfig struct {
	Mode    string          `json:"mode"`
	Execute *ExecuteOptions `json:"execute,omitempty"`
}

func NewService(store *db.Store, keys *crypto.UnlockedKeys, hub *msync.Hub, dataDir, attachmentsDir string, clock func() time.Time) *Service {
	if clock == nil {
		clock = time.Now
	}
	return &Service{store: store, keys: keys, hub: hub, dataDir: dataDir, attachmentsDir: attachmentsDir,
		clock: clock, active: make(map[string]*operation), subs: make(map[string]map[chan Progress]struct{})}
}

func newID() (string, error) {
	id, err := uuid.NewV7()
	return id.String(), err
}

func (s *Service) now() time.Time { return s.clock().UTC() }

func (s *Service) start(ctx context.Context, jobID string) (context.Context, func(), error) {
	id, err := uuid.Parse(jobID)
	if err != nil || id.String() != jobID {
		return nil, nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[jobID] != nil {
		return nil, nil, ErrOperationInProgress
	}
	ctx, cancel := context.WithCancel(ctx)
	op := &operation{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s.active[jobID] = op
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.active, jobID)
		close(op.done)
		s.mu.Unlock()
	}, nil
}

func (s *Service) SubscribeProgress(jobID string) (<-chan Progress, func()) {
	ch := make(chan Progress, 16)
	s.mu.Lock()
	if s.subs[jobID] == nil {
		s.subs[jobID] = make(map[chan Progress]struct{})
	}
	s.subs[jobID][ch] = struct{}{}
	if op := s.active[jobID]; op != nil && op.progress.Stage != "" {
		ch <- op.progress
	}
	s.mu.Unlock()
	return ch, sync.OnceFunc(func() {
		s.mu.Lock()
		delete(s.subs[jobID], ch)
		if len(s.subs[jobID]) == 0 {
			delete(s.subs, jobID)
		}
		close(ch)
		s.mu.Unlock()
	})
}

func (s *Service) progress(jobID string, status Status, stage, entity string, percent int) {
	p := Progress{jobID, status, stage, entity, percent}
	s.mu.Lock()
	defer s.mu.Unlock()
	if op := s.active[jobID]; op != nil {
		op.progress = p
	}
	for ch := range s.subs[jobID] {
		select {
		case ch <- p:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- p
		}
	}
}

func requireAdmin(ctx context.Context, q queryer, id string) error {
	var ok bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='ADMIN' AND status='ACTIVE')`, id).Scan(&ok)
	if err == nil && !ok {
		return ErrForbidden
	}
	return err
}

func (s *Service) CreateJob(ctx context.Context, adminUserID string, req CreateJobRequest) (*Job, error) {
	if req.Mode == "server_path" {
		req.Mode = ModeLocalPath
	}
	if req.Mode != ModeUpload && req.Mode != ModeLocalPath {
		return nil, ErrInvalidRequest
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	cfg, err := jsonText(jobConfig{Mode: req.Mode})
	if err != nil {
		return nil, err
	}
	now := s.now().UnixMilli()
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if err := requireAdmin(ctx, conn, adminUserID); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO import_jobs(id,source_kind,account_policy_json,initiated_by,created_at_ms,updated_at_ms)
			VALUES (?,'mymemos',?,?,?,?)`, id, cfg, adminUserID, now, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetJob(ctx, id)
}

const jobColumns = `id,initiated_by,status,source_kind,source_schema_ver,source_fingerprint,
	account_policy_json,dry_run_summary_json,error_message,created_at_ms,updated_at_ms,finished_at_ms`

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (*Job, error) {
	var job Job
	var cfg, pre string
	var created, updated int64
	var finished sql.NullInt64
	err := row.Scan(&job.ID, &job.InitiatedBy, &job.Status, &job.SourceKind, &job.SchemaVersion, &job.SourceFingerprint,
		&cfg, &pre, &job.ErrorCode, &created, &updated, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var config jobConfig
	if err := json.Unmarshal([]byte(cfg), &config); err != nil {
		return nil, err
	}
	job.Mode = config.Mode
	if pre != "{}" {
		job.Preflight = &Preflight{}
		if err := json.Unmarshal([]byte(pre), job.Preflight); err != nil {
			return nil, err
		}
	}
	job.CreatedAt, job.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	if finished.Valid {
		t := time.UnixMilli(finished.Int64).UTC()
		job.FinishedAt = &t
	}
	return &job, nil
}

func (s *Service) attachProgress(job *Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op := s.active[job.ID]; op != nil && op.progress.Stage != "" {
		p := op.progress
		job.Progress = &p
	}
}

func (s *Service) GetJob(ctx context.Context, jobID string) (*Job, error) {
	job, err := scanJob(s.store.Reader().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM import_jobs WHERE id=?`, jobID))
	if err == nil {
		s.attachProgress(job)
	}
	return job, err
}

func (s *Service) ListJobs(ctx context.Context, adminUserID string, activeOnly bool) ([]Job, error) {
	if err := requireAdmin(ctx, s.store.Reader(), adminUserID); err != nil {
		return nil, err
	}
	rows, err := s.store.Reader().QueryContext(ctx, `SELECT `+jobColumns+` FROM import_jobs
		WHERE NOT ? OR status IN ('created','uploading','snapshotted','preflight_ok','preflight_failed','running')
		ORDER BY created_at_ms DESC,id DESC`, activeOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]Job, 0)
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		s.attachProgress(job)
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

func (s *Service) state(ctx context.Context, jobID string, status Status, code string, finished bool) error {
	now := s.now().UnixMilli()
	var end any
	if finished {
		end = now
	}
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `UPDATE import_jobs SET status=?,error_message=?,updated_at_ms=?,finished_at_ms=? WHERE id=?`, status, code, now, end, jobID)
		return err
	})
}

func (s *Service) jobPath(id string) string { return filepath.Join(s.dataDir, "tmp", "import_"+id) }

func (s *Service) removeJob(id string) error {
	parent := filepath.Join(s.dataDir, "tmp")
	root, err := os.OpenRoot(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll("import_" + id)
}

func (s *Service) openJob(id string) (*os.Root, error) {
	return openPrivateDir(s.dataDir, filepath.Join("tmp", "import_"+id))
}

// CancelOrCleanup waits for an in-process operation to finish rolling back. Terminal jobs retain their report.
func (s *Service) CancelOrCleanup(ctx context.Context, jobID string) error {
	for {
		opCtx, finish, err := s.start(ctx, jobID)
		if errors.Is(err, ErrOperationInProgress) {
			s.mu.Lock()
			op := s.active[jobID]
			if op != nil {
				op.cancel()
			}
			s.mu.Unlock()
			if op != nil {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-op.done:
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		defer finish()
		job, err := s.GetJob(opCtx, jobID)
		if err != nil {
			return err
		}
		switch job.Status {
		case StatusRunning:
			return ErrOperationInProgress
		case StatusCompleted, StatusFailed, StatusRolledBack, StatusCancelled:
		default:
			if err := s.state(opCtx, jobID, StatusCancelled, "", true); err != nil {
				return err
			}
			s.progress(jobID, StatusCancelled, "cancelled", "", 100)
		}
		return s.cleanPublication(jobID, job.Status == StatusCompleted)
	}
}

func (s *Service) GetReportJSON(ctx context.Context, jobID string) (json.RawMessage, error) {
	var raw string
	err := s.store.Reader().QueryRowContext(ctx, `SELECT report_json FROM import_jobs WHERE id=?`, jobID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if raw == "{}" {
		return nil, ErrInvalidState
	}
	return json.RawMessage(raw), nil
}

func (s *Service) GetReportMarkdown(ctx context.Context, jobID string) (string, error) {
	raw, err := s.GetReportJSON(ctx, jobID)
	if err != nil {
		return "", err
	}
	var report Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return "", err
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Migration report\n\nJob **%s** · **%s**\n\nSource **%s %s**\n\n", report.JobID, report.Status, report.Source.DetectedProduct, report.Source.DetectedSchemaVersion)
	fmt.Fprintf(&out, "Source checksums matched: %t. WAL provided: %t. WAL warning acknowledged: %t.\n\n",
		report.Source.SourceFilesVerifiedReadOnly, report.Source.WalFileProvided, report.Source.WalMissingWarningAcknowledged)
	out.WriteString("| Entity | Source | Imported | Skipped | Quarantined | Modified in target |\n| --- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, name := range sortedKeys(report.Summary) {
		c := report.Summary[name]
		fmt.Fprintf(&out, "| %s | %d | %d | %d | %d | %d |\n", name, c.SourceCount, c.ImportedCount, c.SkippedIdempotentCount, c.QuarantinedOrphanCount, c.ModifiedInTargetCount)
	}
	v := report.IntegrityVerification
	var archived int
	if attachments := report.Summary["attachments"]; attachments != nil {
		archived = attachments.Breakdown["archivedByPolicy"]
	}
	fmt.Fprintf(&out, "\nCredentials excluded by policy **%d**. Attachments archived by policy **%d**.\n",
		report.PolicyExclusions["credentials"], archived)
	fmt.Fprintf(&out, "\nTarget integrity **%s**. Verified content **%d/%d**. Verified attachment blobs **%d**.\n", v.TargetIntegrityCheck, v.ContentHashMatchedCount, v.ContentHashSampleCount, v.AttachmentBytesVerifiedCount)
	for _, table := range report.ExtensionsArchived.UnknownTables {
		fmt.Fprintf(&out, "\n- Archived table `%s` (%d rows).\n", table.TableName, table.RowCount)
	}
	for _, column := range report.ExtensionsArchived.UnknownColumns {
		fmt.Fprintf(&out, "\n- Archived column `%s.%s` (%d non-null rows).\n", column.TableName, column.ColumnName, column.NonNullRowCount)
	}
	for _, key := range report.ExtensionsArchived.UnknownPayloadKeys {
		fmt.Fprintf(&out, "\n- Archived JSON key `%s.%s` (%d rows).\n", key.TableName, key.Key, key.RowCount)
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(&out, "\n- %s (%d). %s\n", warning.Code, warning.Count, warning.Detail)
	}
	if report.ErrorCode != "" {
		fmt.Fprintf(&out, "\nError **%s**\n", report.ErrorCode)
	}
	return out.String(), nil
}

func errorCode(err error, fallback string) string {
	for _, public := range []error{ErrInvalidSQLiteFile, ErrCorruptSQLite, ErrUnsupportedSchema, ErrSourceChanged, ErrUnsafePath, ErrIncompleteUpload, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, public) {
			return strings.SplitN(public.Error(), ":", 2)[0]
		}
	}
	return fallback
}
