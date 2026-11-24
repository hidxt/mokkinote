package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/niannian"
)

const maxNiannianAudioBytes = 25 << 20 // 25 MiB ceiling matching Whisper limit

// ============================================================================
// Admin BYOK Multimodal AI Providers (ADMIN + JWT-only)
// ============================================================================

func (s *Server) handleListAdminAIProviders(w http.ResponseWriter, r *http.Request) {
	items, err := s.aiSvc.ListProviders(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateAdminAIProvider(w http.ResponseWriter, r *http.Request) {
	var req ai.CreateProviderRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	prov, err := s.aiSvc.CreateProvider(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, prov)
}

func (s *Server) handleUpdateAdminAIProvider(w http.ResponseWriter, r *http.Request) {
	providerID := chi.URLParam(r, "providerId")
	var req ai.UpdateProviderRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	prov, err := s.aiSvc.UpdateProvider(r.Context(), providerID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, prov)
}

func (s *Server) handleDeleteAdminAIProvider(w http.ResponseWriter, r *http.Request) {
	providerID := chi.URLParam(r, "providerId")
	if err := s.aiSvc.DeleteProvider(r.Context(), providerID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestAdminAIProvider(w http.ResponseWriter, r *http.Request) {
	providerID := chi.URLParam(r, "providerId")
	res, err := s.aiSvc.TestProvider(r.Context(), providerID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

// ============================================================================
// Niannian ("念念") Private User-Scoped Workspace
// ============================================================================

func (s *Server) handleGetNiannianSettings(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	prefs, err := s.niannianSvc.GetSettings(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, prefs)
}

func (s *Server) handleUpdateNiannianSettings(w http.ResponseWriter, r *http.Request) {
	var req niannian.UpdateSettingsRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	prefs, err := s.niannianSvc.UpdateSettings(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, prefs)
}

func (s *Server) handleListNiannianMoments(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	view := strings.TrimSpace(q.Get("view"))
	dateFilter := strings.TrimSpace(q.Get("date"))
	cursor := strings.TrimSpace(q.Get("cursor"))
	var limit int
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Invalid limit parameter.", nil)
			return
		}
		limit = n
	}

	res, err := s.niannianSvc.ListMoments(r.Context(), p.UserID, view, dateFilter, limit, cursor)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeListJSON(w, r, res.Items, res.NextCursor != nil, res.NextCursor)
}

func (s *Server) handleCreateNiannianMoment(w http.ResponseWriter, r *http.Request) {
	var req niannian.CreateMomentRequest
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	moment, err := s.niannianSvc.CreateMoment(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, moment.Revision))
	writeJSON(w, r, http.StatusCreated, moment)
}

func (s *Server) handleGetNiannianMoment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	moment, err := s.niannianSvc.GetMoment(r.Context(), p.UserID, momentID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, moment.Revision))
	writeJSON(w, r, http.StatusOK, moment)
}

func (s *Server) handleUpdateNiannianMoment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	var req niannian.UpdateMomentRequest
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
	moment, err := s.niannianSvc.UpdateMoment(r.Context(), p.UserID, momentID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, moment.Revision))
	writeJSON(w, r, http.StatusOK, moment)
}

func (s *Server) handleDeleteNiannianMoment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	permanent := false
	if v := parseOptionalBool(r.URL.Query().Get("permanent")); v != nil {
		permanent = *v
	}
	var err error
	if permanent {
		err = s.niannianSvc.DeleteMomentPermanent(r.Context(), p.UserID, momentID)
	} else {
		err = s.niannianSvc.DeleteMoment(r.Context(), p.UserID, momentID)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleChatNiannianMoment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	var req niannian.ChatRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	wantsSSE := requestWantsSSE(r.Header.Get("Accept"))
	if !wantsSSE {
		res, err := s.niannianSvc.StreamChat(r.Context(), p.UserID, momentID, req, nil, nil)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, res)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Streaming unsupported.", nil)
		return
	}

	started := false
	startSSE := func() {
		if started {
			return
		}
		started = true
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}

	onDelta := func(chunk string) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		startSSE()
		return writeSSEChecked(w, flusher, "delta", map[string]string{"delta": chunk})
	}
	onMemory := func(mem niannian.Memory) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		startSSE()
		return writeSSEChecked(w, flusher, "memory_extracted", map[string]any{"memory": mem})
	}

	res, err := s.niannianSvc.StreamChat(r.Context(), p.UserID, momentID, req, onDelta, onMemory)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if !started {
			writeServiceError(w, r, err)
			return
		}
		_ = writeSSEChecked(w, flusher, "error", sseErrorPayload(err))
		return
	}
	startSSE()
	_ = writeSSEChecked(w, flusher, "done", res)
}

func (s *Server) handleGenerateNiannianDiary(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	var req struct {
		Stream    *bool  `json:"stream"`
		StyleHint string `json:"styleHint"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	wantsSSE := requestWantsSSE(r.Header.Get("Accept"))
	if req.Stream != nil {
		wantsSSE = *req.Stream
	}
	if !wantsSSE {
		diary, err := s.niannianSvc.GenerateDiaryWithStyle(r.Context(), p.UserID, momentID, req.StyleHint, nil)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, diary)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Streaming unsupported.", nil)
		return
	}

	started := false
	startSSE := func() {
		if started {
			return
		}
		started = true
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}

	onDelta := func(chunk string) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		startSSE()
		return writeSSEChecked(w, flusher, "delta", map[string]string{"delta": chunk})
	}

	diary, err := s.niannianSvc.GenerateDiaryWithStyle(r.Context(), p.UserID, momentID, req.StyleHint, onDelta)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if !started {
			writeServiceError(w, r, err)
			return
		}
		_ = writeSSEChecked(w, flusher, "error", sseErrorPayload(err))
		return
	}
	startSSE()
	_ = writeSSEChecked(w, flusher, "done", diary)
}

func (s *Server) handleSaveNiannianDiaryAsNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	momentID := chi.URLParam(r, "momentId")
	var req struct {
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	idempKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempKey == "" {
		idempKey = strings.TrimSpace(req.IdempotencyKey)
	}

	res, err := s.niannianSvc.SaveDiaryAsNote(r.Context(), p.UserID, momentID, idempKey)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (s *Server) handleTranscribeNiannianAudio(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, maxNiannianAudioBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Audio file exceeds maximum size limit (25 MiB).", nil)
			return
		}
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Invalid multipart audio upload.", nil)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, hdr, err := r.FormFile("audio")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Missing multipart 'audio' field.", nil)
		return
	}
	defer file.Close()

	audioBytes, err := io.ReadAll(io.LimitReader(file, maxNiannianAudioBytes+1))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Failed to read audio upload.", nil)
		return
	}
	if len(audioBytes) > maxNiannianAudioBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Audio file exceeds maximum size limit (25 MiB).", nil)
		return
	}

	language := strings.TrimSpace(r.FormValue("language"))
	mimeType := strings.TrimSpace(hdr.Header.Get("Content-Type"))
	res, err := s.niannianSvc.TranscribeAudioWithLanguage(r.Context(), p.UserID, hdr.Filename, mimeType, language, audioBytes)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (s *Server) handleListNiannianMemories(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.niannianSvc.ListMemories(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("limit")) == "" && strings.TrimSpace(q.Get("cursor")) == "" {
		writeListJSON(w, r, items, false, nil)
		return
	}
	limit, offset := parsePagination(r, 50)
	if offset >= len(items) {
		writeListJSON(w, r, []niannian.Memory{}, false, nil)
		return
	}
	end := min(offset+limit, len(items))
	hasMore := end < len(items)
	page := items[offset:end]
	writeListJSON(w, r, page, hasMore, makeNextCursor(offset, len(page), hasMore))
}

func (s *Server) handleCreateNiannianMemory(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		Content        string  `json:"content"`
		SourceMomentID *string `json:"sourceMomentId"`
		SourceQuote    string  `json:"sourceQuote"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	mem, err := s.niannianSvc.CreateManualMemoryWithSource(r.Context(), p.UserID, req.Content, req.SourceMomentID, req.SourceQuote)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, mem)
}

func (s *Server) handleDeleteNiannianMemory(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	memoryID := chi.URLParam(r, "memoryId")
	if err := s.niannianSvc.DeleteMemory(r.Context(), p.UserID, memoryID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// ============================================================================
// SSE Helpers
// ============================================================================

func requestWantsSSE(accept string) bool {
	lower := strings.ToLower(accept)
	if strings.Contains(lower, "text/event-stream") {
		return true
	}
	if strings.Contains(lower, "application/json") {
		return false
	}
	return true
}

func writeSSEChecked(w http.ResponseWriter, flusher http.Flusher, event string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(b)); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func sseErrorPayload(err error) map[string]string {
	code := "INTERNAL_ERROR"
	msg := "Stream interrupted."
	var revErr *auth.RevisionConflictError
	switch {
	case errors.As(err, &revErr), errors.Is(err, auth.ErrRevisionConflict):
		code = "REVISION_CONFLICT"
		msg = "Resource was modified by another session."
	case errors.Is(err, ai.ErrSSRFBlocked):
		code = "SSRF_BLOCKED"
		msg = err.Error()
	case errors.Is(err, ai.ErrAINotConfigured):
		code = "AI_NOT_CONFIGURED"
		msg = err.Error()
	case errors.Is(err, ai.ErrSTTNotConfigured):
		code = "STT_NOT_CONFIGURED"
		msg = err.Error()
	case errors.Is(err, ai.ErrAIUpstream):
		code = "AI_UPSTREAM_ERROR"
		msg = err.Error()
	case errors.Is(err, auth.ErrNotFound):
		code = "NOT_FOUND"
		msg = "Resource not found."
	case errors.Is(err, auth.ErrValidation):
		code = "VALIDATION_ERROR"
		msg = err.Error()
	}
	return map[string]string{"code": code, "message": msg}
}
