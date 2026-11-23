package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/migration"
)

type migUploadSession struct {
	JobID       string
	FileKind    string
	TotalChunks int
	TotalSize   int64
}

type migrationJobDTO struct {
	JobID                 string     `json:"jobId"`
	SourceType            string     `json:"sourceType"`
	Mode                  string     `json:"mode"`
	SourceKind            string     `json:"sourceKind"`
	DetectedProduct       string     `json:"detectedProduct"`
	DetectedSchemaVersion string     `json:"detectedSchemaVersion,omitempty"`
	SourceSchemaVer       string     `json:"sourceSchemaVer,omitempty"`
	SourceFingerprint     string     `json:"sourceFingerprint,omitempty"`
	Status                string     `json:"status"`
	Stage                 string     `json:"stage,omitempty"`
	Phase                 string     `json:"phase,omitempty"`
	ProgressPercent       int        `json:"progressPercent"`
	CurrentEntity         string     `json:"currentEntity,omitempty"`
	ErrorMessage          string     `json:"errorMessage,omitempty"`
	WalMissingWarning     bool       `json:"walMissingWarning"`
	SourceWalPresent      bool       `json:"sourceWalPresent"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
	CompletedAt           *time.Time `json:"completedAt"`
	FinishedAt            *time.Time `json:"finishedAt"`
}

func toMigrationJobDTO(j *migration.Job) migrationJobDTO {
	sourceType := "upload"
	if j.Mode == migration.ModeLocalPath {
		sourceType = "server_path"
	}
	dto := migrationJobDTO{
		JobID:                 j.ID,
		SourceType:            sourceType,
		Mode:                  j.Mode,
		SourceKind:            j.SourceKind,
		DetectedProduct:       j.SourceKind,
		DetectedSchemaVersion: j.SchemaVersion,
		SourceSchemaVer:       j.SchemaVersion,
		SourceFingerprint:     j.SourceFingerprint,
		Status:                string(j.Status),
		ErrorMessage:          j.ErrorCode,
		CreatedAt:             j.CreatedAt,
		UpdatedAt:             j.UpdatedAt,
		CompletedAt:           j.FinishedAt,
		FinishedAt:            j.FinishedAt,
	}
	if j.Preflight != nil {
		dto.WalMissingWarning = j.Preflight.WalMissingWarning
		dto.SourceWalPresent = j.Preflight.Source.WalFileProvided
	}
	if j.Progress != nil {
		dto.Stage = j.Progress.Stage
		dto.Phase = j.Progress.Stage
		dto.ProgressPercent = j.Progress.Percent
		dto.CurrentEntity = j.Progress.Entity
	} else if j.Status == migration.StatusCompleted || j.Status == migration.StatusPreflightOK {
		dto.ProgressPercent = 100
	}
	return dto
}

type migrationPreflightDTO struct {
	JobID                 string                     `json:"jobId"`
	Status                string                     `json:"status"`
	DetectedProduct       string                     `json:"detectedProduct"`
	DetectedSchemaVersion string                     `json:"detectedSchemaVersion"`
	SourceSchemaVer       string                     `json:"sourceSchemaVer"`
	IntegrityCheck        string                     `json:"integrityCheck"`
	IntegrityCheckOk      bool                       `json:"integrityCheckOk"`
	WalModeDetected       bool                       `json:"walModeDetected"`
	WalFileProvided       bool                       `json:"walFileProvided"`
	WalMissingWarning     bool                       `json:"walMissingWarning"`
	SourceFingerprint     string                     `json:"sourceFingerprint"`
	Counts                map[string]int             `json:"counts"`
	TableCounts           map[string]int             `json:"tableCounts"`
	DuplicateHits         map[string]int             `json:"duplicateHits"`
	LegacyUsers           []migrationLegacyUserDTO   `json:"legacyUsers"`
	UnknownTables         []migrationUnknownTableDTO `json:"unknownTables"`
	UnknownColumns        []migrationUnknownColDTO   `json:"unknownColumns"`
	OrphanAttachments     int                        `json:"orphanAttachments"`
	MissingBlobCount      int                        `json:"missingBlobCount"`
	LegacyShareCount      int                        `json:"legacyShareCount"`
	Warnings              []migration.Warning        `json:"warnings"`
}

type migrationLegacyUserDTO struct {
	LegacyUserID string `json:"legacyUserId"`
	Username     string `json:"username"`
	Nickname     string `json:"nickname"`
	Role         string `json:"role"`
	MemoCount    int    `json:"memoCount"`
	NoteCount    int    `json:"noteCount"`
}

type migrationUnknownTableDTO struct {
	TableName string `json:"tableName"`
	RowCount  int    `json:"rowCount"`
}

type migrationUnknownColDTO struct {
	TableName  string `json:"tableName"`
	ColumnName string `json:"columnName"`
}

func toMigrationPreflightDTO(job *migration.Job, pre *migration.Preflight) migrationPreflightDTO {
	tc := pre.TableCounts
	if tc == nil {
		tc = map[string]int{}
	}
	counts := map[string]int{
		"notes":        tc["notes"],
		"comments":     tc["comments"],
		"links":        tc["links"],
		"attachments":  tc["attachments"],
		"reactions":    tc["reactions"],
		"shares":       tc["shares"],
		"tags":         tc["tags"],
		"tagStyles":    tc["tagStyles"],
		"savedFilters": tc["savedFilters"],
	}
	if counts["notes"] == 0 && tc["memo"] > 0 {
		counts["notes"] = tc["memo"]
	}
	if counts["attachments"] == 0 && tc["attachment"]+tc["resource"] > 0 {
		counts["attachments"] = tc["attachment"] + tc["resource"]
	}
	if counts["reactions"] == 0 && tc["reaction"] > 0 {
		counts["reactions"] = tc["reaction"]
	}
	if counts["shares"] == 0 && tc["memo_share"] > 0 {
		counts["shares"] = tc["memo_share"]
	}

	users := make([]migrationLegacyUserDTO, 0, len(pre.Users))
	for _, u := range pre.Users {
		users = append(users, migrationLegacyUserDTO{
			LegacyUserID: strconv.FormatInt(u.ID, 10),
			Username:     u.Username,
			Nickname:     u.Nickname,
			Role:         u.Role,
			MemoCount:    counts["notes"],
			NoteCount:    counts["notes"],
		})
	}

	unkTables := make([]migrationUnknownTableDTO, 0, len(pre.UnknownTables))
	for _, tbl := range pre.UnknownTables {
		unkTables = append(unkTables, migrationUnknownTableDTO{TableName: tbl, RowCount: tc[tbl]})
	}

	unkCols := make([]migrationUnknownColDTO, 0)
	colTables := make([]string, 0, len(pre.UnknownColumns))
	for tbl := range pre.UnknownColumns {
		colTables = append(colTables, tbl)
	}
	slices.Sort(colTables)
	for _, tbl := range colTables {
		for _, col := range pre.UnknownColumns[tbl] {
			unkCols = append(unkCols, migrationUnknownColDTO{TableName: tbl, ColumnName: col})
		}
	}

	warnings := pre.Warnings
	if warnings == nil {
		warnings = []migration.Warning{}
	}

	return migrationPreflightDTO{
		JobID:                 job.ID,
		Status:                string(job.Status),
		DetectedProduct:       pre.Source.DetectedProduct,
		DetectedSchemaVersion: pre.Source.DetectedSchemaVersion,
		SourceSchemaVer:       pre.Source.DetectedSchemaVersion,
		IntegrityCheck:        "ok",
		IntegrityCheckOk:      true,
		WalModeDetected:       pre.Source.WalModeDetected,
		WalFileProvided:       pre.Source.WalFileProvided,
		WalMissingWarning:     pre.WalMissingWarning,
		SourceFingerprint:     job.SourceFingerprint,
		Counts:                counts,
		TableCounts:           tc,
		DuplicateHits: map[string]int{
			"notes":       pre.ExistingEntityCount,
			"attachments": 0,
		},
		LegacyUsers:       users,
		UnknownTables:     unkTables,
		UnknownColumns:    unkCols,
		OrphanAttachments: pre.OrphanCount,
		MissingBlobCount:  pre.MissingAttachmentCount,
		LegacyShareCount:  counts["shares"],
		Warnings:          warnings,
	}
}

func (s *Server) handleListMigrationJobs(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	activeOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("active_only")), "true") ||
		strings.TrimSpace(r.URL.Query().Get("active_only")) == "1"
	jobs, err := s.migSvc.ListJobs(r.Context(), p.UserID, activeOnly)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	items := make([]migrationJobDTO, 0, len(jobs))
	for i := range jobs {
		items = append(items, toMigrationJobDTO(&jobs[i]))
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateMigrationJob(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		SourceType string `json:"sourceType"`
		IngestMode string `json:"ingestMode"`
		Mode       string `json:"mode"`
		SourceKind string `json:"sourceKind"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = strings.TrimSpace(req.SourceType)
	}
	if mode == "" {
		mode = strings.TrimSpace(req.IngestMode)
	}
	if mode == "" {
		mode = migration.ModeUpload
	}
	job, err := s.migSvc.CreateJob(r.Context(), p.UserID, migration.CreateJobRequest{Mode: mode})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, toMigrationJobDTO(job))
}

func (s *Server) handleGetMigrationJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toMigrationJobDTO(job))
}

func (s *Server) handleMigrationSourcePath(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	var req struct {
		DBPath    string  `json:"dbPath"`
		AssetsDir *string `json:"assetsDir"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	dbPath := strings.TrimSpace(req.DBPath)
	if dbPath == "" {
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "dbPath is required.", nil)
		return
	}
	var assetsDir string
	if req.AssetsDir != nil {
		assetsDir = strings.TrimSpace(*req.AssetsDir)
	}

	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	if job.Mode != migration.ModeLocalPath {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Job is not configured for server_path/local_path mode.", nil)
		return
	}

	// Quick existence check without mutating source; full containment & snapshot checks run in SnapshotAndPreflight.
	if _, statErr := os.Stat(dbPath); statErr != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Source database path does not exist or is unreadable.", nil)
		return
	}

	s.migMu.Lock()
	s.migLocalOpts[jobID] = migration.LocalOptions{DBPath: dbPath, AssetsDir: assetsDir}
	s.migMu.Unlock()

	writeJSON(w, r, http.StatusOK, toMigrationJobDTO(job))
}

func (s *Server) handleInitMigrationUpload(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	var req struct {
		FileKind  string `json:"fileKind"`
		FileRole  string `json:"fileRole"`
		Filename  string `json:"filename"`
		TotalSize int64  `json:"totalSize"`
		SHA256    string `json:"sha256"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	kind := strings.TrimSpace(req.FileKind)
	if kind == "" {
		kind = strings.TrimSpace(req.FileRole)
	}
	totalParts := int((req.TotalSize + migration.ChunkSize - 1) / migration.ChunkSize)
	if totalParts < 1 {
		totalParts = 1
	}
	if err := s.migSvc.InitUpload(r.Context(), jobID, kind, totalParts, req.SHA256); err != nil {
		writeServiceError(w, r, err)
		return
	}

	uploadID := auth.NewUUIDv7()
	s.migMu.Lock()
	s.migUploads[uploadID] = migUploadSession{
		JobID:       jobID,
		FileKind:    kind,
		TotalChunks: totalParts,
		TotalSize:   req.TotalSize,
	}
	s.migMu.Unlock()

	writeJSON(w, r, http.StatusCreated, map[string]any{
		"uploadId":   uploadID,
		"chunkSize":  migration.ChunkSize,
		"totalParts": totalParts,
	})
}

func (s *Server) handleUploadMigrationPart(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	uploadID := chi.URLParam(r, "uploadId")
	partNum, err := strconv.Atoi(chi.URLParam(r, "partNumber"))
	if err != nil || partNum < 1 {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Invalid partNumber (must be >= 1).", nil)
		return
	}

	s.migMu.Lock()
	sess, ok := s.migUploads[uploadID]
	s.migMu.Unlock()
	if !ok || sess.JobID != jobID {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "Migration upload session not found.", nil)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, migration.ChunkSize+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Chunk exceeds 4 MiB limit.", nil)
		return
	}
	chunkSHA := strings.TrimSpace(r.Header.Get("X-Chunk-SHA256"))
	if err := s.migSvc.UploadChunk(r.Context(), jobID, sess.FileKind, partNum-1, sess.TotalChunks, chunkSHA, data); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"partNumber":    partNum,
		"receivedBytes": len(data),
	})
}

func (s *Server) handleCompleteMigrationUpload(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	uploadID := chi.URLParam(r, "uploadId")

	s.migMu.Lock()
	sess, ok := s.migUploads[uploadID]
	if ok && sess.JobID == jobID {
		delete(s.migUploads, uploadID)
	}
	s.migMu.Unlock()
	if !ok || sess.JobID != jobID {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "Migration upload session not found.", nil)
		return
	}

	if err := s.migSvc.CompleteUpload(r.Context(), jobID, sess.FileKind); err != nil {
		writeServiceError(w, r, err)
		return
	}
	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toMigrationJobDTO(job))
}

// handleUploadMigrationChunkDirect supports PUT /api/v1/admin/migrations/jobs/{jobId}/chunks?file_kind=db&chunk_index=0&total_chunks=1
func (s *Server) handleUploadMigrationChunkDirect(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	q := r.URL.Query()
	fileKind := strings.TrimSpace(q.Get("file_kind"))
	chunkIndex, err1 := strconv.Atoi(strings.TrimSpace(q.Get("chunk_index")))
	totalChunks, err2 := strconv.Atoi(strings.TrimSpace(q.Get("total_chunks")))
	if fileKind == "" || err1 != nil || err2 != nil || chunkIndex < 0 || totalChunks < 1 {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "file_kind, chunk_index (>=0), and total_chunks (>=1) query parameters are required.", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, migration.ChunkSize+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Chunk exceeds 4 MiB limit.", nil)
		return
	}
	chunkSHA := strings.TrimSpace(r.Header.Get("X-Chunk-SHA256"))
	if err := s.migSvc.UploadChunk(r.Context(), jobID, fileKind, chunkIndex, totalChunks, chunkSHA, data); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"fileKind":      fileKind,
		"chunkIndex":    chunkIndex,
		"totalChunks":   totalChunks,
		"receivedBytes": len(data),
	})
}

func (s *Server) handlePreflightMigrationJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	var bodyOpts migration.LocalOptions
	if err := decodeJSON(w, r, &bodyOpts, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	opts := bodyOpts
	if opts == (migration.LocalOptions{}) {
		s.migMu.Lock()
		if saved, ok := s.migLocalOpts[jobID]; ok {
			opts = saved
		}
		s.migMu.Unlock()
	}

	pre, err := s.migSvc.SnapshotAndPreflight(r.Context(), jobID, opts)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toMigrationPreflightDTO(job, pre))
}

// flexInt64 accepts legacyUserId as either JSON string ("1") from frontend or JSON integer (1).
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		v, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64)
		if err != nil {
			return fmt.Errorf("invalid legacyUserId %q: %w", str, err)
		}
		*f = flexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = flexInt64(v)
	return nil
}

func (s *Server) handleExecuteMigrationJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	var req struct {
		AcknowledgeWalWarning bool   `json:"acknowledgeWalWarning"`
		AccountMapping        string `json:"accountMapping"`
		DuplicatePolicy       string `json:"duplicatePolicy"`
		ConflictPolicy        string `json:"conflictPolicy"`
		SharePolicy           string `json:"sharePolicy"`
		UserMappings          []struct {
			LegacyUserID flexInt64 `json:"legacyUserId"`
			TargetMode   string    `json:"targetMode"`
			TargetUserID string    `json:"targetUserId"`
		} `json:"userMappings"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	mappings := make([]migration.UserMapping, 0, len(req.UserMappings))
	for _, m := range req.UserMappings {
		mappings = append(mappings, migration.UserMapping{
			LegacyUserID: int64(m.LegacyUserID),
			TargetMode:   m.TargetMode,
			TargetUserID: m.TargetUserID,
		})
	}
	opts := migration.ExecuteOptions{
		AcknowledgeWalWarning: req.AcknowledgeWalWarning,
		AccountMapping:        req.AccountMapping,
		DuplicatePolicy:       req.DuplicatePolicy,
		ConflictPolicy:        req.ConflictPolicy,
		SharePolicy:           req.SharePolicy,
		UserMappings:          mappings,
	}

	job, err := s.migSvc.StartExecute(r.Context(), jobID, opts)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusAccepted, toMigrationJobDTO(job))
}

func (s *Server) handleCancelMigrationJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	if err := s.migSvc.CancelOrCleanup(r.Context(), jobID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	s.migMu.Lock()
	delete(s.migLocalOpts, jobID)
	s.migMu.Unlock()

	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toMigrationJobDTO(job))
}

func (s *Server) handleCleanupMigrationStaging(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	if err := s.migSvc.CancelOrCleanup(r.Context(), jobID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	s.migMu.Lock()
	delete(s.migLocalOpts, jobID)
	s.migMu.Unlock()
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetMigrationReport(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	switch format {
	case "markdown", "md":
		md, err := s.migSvc.GetReportMarkdown(r.Context(), jobID)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="migration-report-%s.md"`, jobID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(md))
	case "json":
		raw, err := s.migSvc.GetReportJSON(r.Context(), jobID)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, raw)
	default:
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "format must be json or markdown.", nil)
	}
}

func (s *Server) handleStreamMigrationJobEvents(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	job, err := s.migSvc.GetJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Streaming unsupported.", nil)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Subscribe BEFORE emitting initial snapshot so no terminal event is missed.
	ch, cancel := s.migSvc.SubscribeProgress(jobID)
	defer cancel()

	// Re-fetch latest state after subscribing.
	if latest, err := s.migSvc.GetJob(r.Context(), jobID); err == nil {
		job = latest
	}
	initial := migration.Progress{
		JobID:  job.ID,
		Status: job.Status,
		Stage:  string(job.Status),
	}
	if job.Progress != nil {
		initial = *job.Progress
	} else if isTerminalMigrationStatus(job.Status) {
		initial.Percent = 100
	}
	writeSSEEvent(w, flusher, "progress", initial)
	if isTerminalMigrationStatus(job.Status) {
		return
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = w.Write([]byte(": heartbeat\n\n"))
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			writeSSEEvent(w, flusher, "progress", ev)
			if isTerminalMigrationStatus(ev.Status) {
				return
			}
		}
	}
}

func isTerminalMigrationStatus(st migration.Status) bool {
	switch st {
	case migration.StatusCompleted, migration.StatusFailed, migration.StatusRolledBack, migration.StatusCancelled:
		return true
	default:
		return false
	}
}
