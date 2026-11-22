package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/mindmaps"
)

// --- Attachments ---

func (s *Server) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	limit, offset := parsePagination(r, 30)
	items, hasMore, err := s.attSvc.ListAttachments(r.Context(), p.UserID, q.Get("category"), parseOptionalBool(q.Get("unlinked")), q.Get("q"), limit, offset)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeListJSON(w, r, items, hasMore, makeNextCursor(offset, len(items), hasMore))
}

func (s *Server) handleUploadAttachmentDirect(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, attachments.DefaultDirectUploadMaxBytes+1024*1024)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Invalid or oversized multipart upload.", nil)
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Missing multipart 'file' field.", nil)
		return
	}
	defer file.Close()

	stripExif := true
	if v := strings.TrimSpace(r.FormValue("stripExif")); v != "" {
		stripExif = !strings.EqualFold(v, "false") && v != "0"
	}
	declaredMime := hdr.Header.Get("Content-Type")
	att, err := s.attSvc.UploadDirect(r.Context(), p.UserID, hdr.Filename, declaredMime, file, stripExif)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, att)
}

func (s *Server) handleInitAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		Filename  string `json:"filename"`
		MimeType  string `json:"mimeType"`
		TotalSize int64  `json:"totalSize"`
		SHA256    string `json:"sha256"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	sess, err := s.attSvc.InitChunkedUpload(r.Context(), p.UserID, req.Filename, req.MimeType, req.TotalSize, req.SHA256)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, sess)
}

func (s *Server) handleUploadAttachmentPart(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	uploadID := chi.URLParam(r, "uploadId")
	partNum, err := strconv.Atoi(chi.URLParam(r, "partNumber"))
	if err != nil || partNum < 1 {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Invalid partNumber.", nil)
		return
	}
	chunkSHA := r.Header.Get("X-Chunk-SHA256")
	received, err := s.attSvc.UploadPart(r.Context(), p.UserID, uploadID, partNum, chunkSHA, r.Body)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"partNumber":    partNum,
		"receivedBytes": received,
	})
}

func (s *Server) handleCompleteAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	uploadID := chi.URLParam(r, "uploadId")
	att, err := s.attSvc.CompleteChunkedUpload(r.Context(), p.UserID, uploadID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, att)
}

func (s *Server) handleAbortAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	uploadID := chi.URLParam(r, "uploadId")
	if err := s.attSvc.AbortChunkedUpload(r.Context(), p.UserID, uploadID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePurgeUnusedAttachments(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		AttachmentIDs []string `json:"attachmentIds"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	cnt, err := s.attSvc.PurgeUnusedAttachments(r.Context(), p.UserID, req.AttachmentIDs)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]int{"deletedCount": cnt})
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	attID := chi.URLParam(r, "attachmentId")
	att, err := s.attSvc.GetAttachment(r.Context(), p.UserID, attID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, att.Revision))
	writeJSON(w, r, http.StatusOK, att)
}

func (s *Server) handleUpdateAttachment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	attID := chi.URLParam(r, "attachmentId")
	var req struct {
		ExpectedRevision int64  `json:"expectedRevision"`
		Filename         string `json:"filename"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	if req.ExpectedRevision == 0 {
		if ifMatch := r.Header.Get("If-Match"); ifMatch != "" {
			rev, err := parseIfMatchRevision(ifMatch)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
				return
			}
			req.ExpectedRevision = rev
		}
	}
	att, err := s.attSvc.UpdateAttachment(r.Context(), p.UserID, attID, req.Filename, req.ExpectedRevision)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, att.Revision))
	writeJSON(w, r, http.StatusOK, att)
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	attID := chi.URLParam(r, "attachmentId")
	if err := s.attSvc.DeleteAttachment(r.Context(), p.UserID, attID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleIssueMediaTicket(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	attID := chi.URLParam(r, "attachmentId")
	if _, err := s.attSvc.GetAttachment(r.Context(), p.UserID, attID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	ticket, exp, err := s.authSvc.IssueMediaTicket(r.Context(), p, attID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]any{
		"mediaTicket": ticket,
		"expiresAt":   exp.UTC().Format(time.RFC3339),
	})
}

// handleGetAttachmentContent serves attachment binary streams via Bearer, 15m media_ticket, or active share_token (SEC-04 & B3).
func (s *Server) handleGetAttachmentContent(w http.ResponseWriter, r *http.Request) {
	attID := chi.URLParam(r, "attachmentId")
	authorized := false

	// 1. Try Bearer JWT / PAT.
	if bearer := extractBearerToken(r); bearer != "" {
		p, err := s.authSvc.AuthenticateBearer(r.Context(), bearer)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		if _, err := s.attSvc.GetAttachment(r.Context(), p.UserID, attID); err != nil {
			writeServiceError(w, r, err)
			return
		}
		authorized = true
	}

	// 2. Try 15m session-bound single-attachment media_ticket.
	if !authorized {
		if ticket := strings.TrimSpace(r.URL.Query().Get("media_ticket")); ticket != "" {
			p, err := s.authSvc.VerifyMediaTicket(r.Context(), ticket, attID)
			if err != nil {
				writeServiceError(w, r, err)
				return
			}
			if _, err := s.attSvc.GetAttachment(r.Context(), p.UserID, attID); err != nil {
				writeServiceError(w, r, err)
				return
			}
			authorized = true
		}
	}

	// 3. Try share_token (strictly verifies direct note_attachments membership for active unexpired share, SEC-04).
	if !authorized {
		if shareToken := strings.TrimSpace(r.URL.Query().Get("share_token")); shareToken != "" {
			if s.notesSvc == nil {
				writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Share access unavailable.", nil)
				return
			}
			ok, err := s.notesSvc.ValidateShareAttachmentAccess(r.Context(), shareToken, attID)
			if err != nil {
				writeServiceError(w, r, err)
				return
			}
			if !ok {
				writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Share token does not grant access to this attachment.", nil)
				return
			}
			authorized = true
		}
	}

	if !authorized {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication, media_ticket, or share_token required.", nil)
		return
	}

	if err := s.attSvc.ServeAttachmentContent(r.Context(), w, r, attID); err != nil {
		writeServiceError(w, r, err)
	}
}

// --- Admin Storage Encryption (S9) ---

func (s *Server) handleGetAdminStorageEncryption(w http.ResponseWriter, r *http.Request) {
	st, err := s.attSvc.GetEncryptionStatus(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleToggleAdminStorageEncryption(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		Enabled         bool   `json:"enabled"`
		ConfirmPassword string `json:"confirmPassword"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	job, err := s.attSvc.ToggleEncryption(r.Context(), p.UserID, req.Enabled, req.ConfirmPassword)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusAccepted, job)
}

func (s *Server) handleGetAdminStorageEncryptionJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	job, err := s.attSvc.GetEncryptionJob(r.Context(), jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, job)
}

func (s *Server) handleRetryAdminStorageEncryptionJob(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	jobID := chi.URLParam(r, "jobId")
	job, err := s.attSvc.RetryEncryptionJob(r.Context(), p.UserID, jobID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusAccepted, job)
}

func (s *Server) handleStreamAdminStorageEncryptionJobEvents(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	job, err := s.attSvc.GetEncryptionJob(r.Context(), jobID)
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

	writeSSEEvent(w, flusher, "progress", job)
	if job.Status == "completed" || job.Status == "failed" || job.Status == "paused" {
		return
	}

	ch, cancel := s.attSvc.SubscribeJobEvents(jobID)
	defer cancel()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = w.Write([]byte(": heartbeat\n\n"))
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			writeSSEEvent(w, flusher, "progress", ev)
			if ev.Status == "completed" || ev.Status == "failed" || ev.Status == "paused" {
				return
			}
		}
	}
}

// --- Mindmaps ---

func (s *Server) handleListMindmaps(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	limit, offset := parsePagination(r, 30)
	items, hasMore, err := s.mmSvc.List(r.Context(), p.UserID, q.Get("status"), q.Get("q"), limit, offset)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeListJSON(w, r, items, hasMore, makeNextCursor(offset, len(items), hasMore))
}

func (s *Server) handleCreateMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req mindmaps.CreateRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	doc, err := s.mmSvc.Create(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, doc.Revision))
	writeJSON(w, r, http.StatusCreated, doc)
}

func (s *Server) handleGetMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	doc, err := s.mmSvc.Get(r.Context(), p.UserID, mmID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, doc.Revision))
	writeJSON(w, r, http.StatusOK, doc)
}

func (s *Server) handleUpdateMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	var req mindmaps.UpdateRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	if req.ExpectedRevision == 0 {
		if ifMatch := r.Header.Get("If-Match"); ifMatch != "" {
			rev, err := parseIfMatchRevision(ifMatch)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
				return
			}
			req.ExpectedRevision = rev
		}
	}
	doc, err := s.mmSvc.Update(r.Context(), p.UserID, mmID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, doc.Revision))
	writeJSON(w, r, http.StatusOK, doc)
}

func (s *Server) handleDeleteMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	var expectedRev int64
	if ifMatch := r.Header.Get("If-Match"); ifMatch != "" {
		rev, err := parseIfMatchRevision(ifMatch)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
			return
		}
		expectedRev = rev
	}
	permanent := strings.EqualFold(r.URL.Query().Get("permanent"), "true")
	if err := s.mmSvc.Delete(r.Context(), p.UserID, mmID, expectedRev, permanent); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRestoreMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	doc, err := s.mmSvc.Restore(r.Context(), p.UserID, mmID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, doc.Revision))
	writeJSON(w, r, http.StatusOK, doc)
}

func (s *Server) handleGetMindmapLinks(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	items, err := s.mmSvc.GetLinks(r.Context(), p.UserID, mmID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleExportMindmap(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	mmID := chi.URLParam(r, "mindmapId")
	var req struct {
		Format string `json:"format"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	format, content, err := s.mmSvc.Export(r.Context(), p.UserID, mmID, req.Format)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]string{
		"format":  format,
		"content": content,
	})
}

// --- Sync Changes & Strictly Isolated User-Scoped SSE (SEC-11) ---

func (s *Server) handleGetSyncChanges(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	var sinceSeq int64
	if raw := strings.TrimSpace(q.Get("since_seq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Invalid since_seq parameter.", nil)
			return
		}
		sinceSeq = v
	}
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	res, err := s.syncSvc.GetChanges(r.Context(), p.UserID, sinceSeq, limit)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (s *Server) handleStreamSyncEvents(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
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

	// Subscribe strictly to the authenticated principal's userID (SEC-11).
	ch, cancel := s.syncSvc.Hub().Subscribe(p.UserID)
	defer cancel()

	// Emit initial ready comment so clients establish stream immediately.
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = w.Write([]byte(": heartbeat\n\n"))
			flusher.Flush()
		case hint, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(hint)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: sync_hint\ndata: %s\n\n", hint.Seq, string(b))
			flusher.Flush()
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(b))
	flusher.Flush()
}
