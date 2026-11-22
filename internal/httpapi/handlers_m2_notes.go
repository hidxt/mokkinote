package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func parsePagination(r *http.Request, defaultLimit int) (limit, offset int) {
	limit = defaultLimit
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	if cur := strings.TrimSpace(r.URL.Query().Get("cursor")); cur != "" {
		if n, err := strconv.Atoi(cur); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

func makeNextCursor(offset, count int, hasMore bool) *string {
	if !hasMore {
		return nil
	}
	s := strconv.Itoa(offset + count)
	return &s
}

func parseOptionalBool(raw string) *bool {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return nil
	}
	v := s == "true" || s == "1"
	return &v
}

// --- Notes ---

func (s *Server) handleListNotes(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	limit, offset := parsePagination(r, 30)

	items, hasMore, err := s.notesSvc.ListNotes(r.Context(), p.UserID, notes.ListNotesFilter{
		Status:             q.Get("status"),
		Visibility:         q.Get("visibility"),
		Tag:                q.Get("tag"),
		Pinned:             parseOptionalBool(q.Get("pinned")),
		HasAttachments:     parseOptionalBool(q.Get("has_attachments")),
		HasIncompleteTasks: parseOptionalBool(q.Get("has_incomplete_tasks")),
		DateFrom:           q.Get("date_from"),
		DateTo:             q.Get("date_to"),
		Query:              q.Get("q"),
		OrderBy:            q.Get("order_by"),
		OrderDir:           q.Get("order_dir"),
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeListJSON(w, r, items, hasMore, makeNextCursor(offset, len(items), hasMore))
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	rawBody, err := readRawJSONBody(w, r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed request body.", nil)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	reqHash := msync.HashRequestBody(rawBody)
	if idemKey != "" && s.syncSvc != nil {
		if rec, err := s.syncSvc.LookupIdempotency(r.Context(), p.UserID, idemKey, "POST /api/v1/notes", reqHash); err != nil {
			writeServiceError(w, r, err)
			return
		} else if rec != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(rec.StatusCode)
			_, _ = w.Write(rec.ResponseJSON)
			return
		}
	}

	var req notes.CreateNoteRequest
	if err := decodeRawJSON(rawBody, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	note, err := s.notesSvc.CreateNote(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, note.Revision))

	respBytes, _ := marshalDataEnvelope(r, note)
	if idemKey != "" && s.syncSvc != nil {
		_ = s.syncSvc.SaveIdempotency(r.Context(), p.UserID, idemKey, "POST /api/v1/notes", reqHash, http.StatusCreated, respBytes)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(respBytes)
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	detail, err := s.notesSvc.GetNoteDetail(r.Context(), p.UserID, noteID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, detail.Revision))
	writeJSON(w, r, http.StatusOK, detail)
}

func (s *Server) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	rawBody, err := readRawJSONBody(w, r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed request body.", nil)
		return
	}
	var req notes.UpdateNoteRequest
	if err := decodeRawJSON(rawBody, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	// Detect presence of optional slice/nullable fields via raw key map.
	var rawMap map[string]json.RawMessage
	if json.Unmarshal(rawBody, &rawMap) == nil {
		if _, ok := rawMap["attachmentIds"]; ok {
			req.HasAttachments = true
		}
		if _, ok := rawMap["linkedNoteIds"]; ok {
			req.HasLinkedNotes = true
		}
		if _, ok := rawMap["tags"]; ok {
			req.HasTags = true
		}
		if v, ok := rawMap["location"]; ok && strings.TrimSpace(string(v)) == "null" {
			req.ClearLocation = true
		}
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

	note, err := s.notesSvc.UpdateNote(r.Context(), p.UserID, noteID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, note.Revision))
	writeJSON(w, r, http.StatusOK, note)
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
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
	if err := s.notesSvc.DeleteNote(r.Context(), p.UserID, noteID, expectedRev, permanent); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRestoreNote(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	note, err := s.notesSvc.RestoreNote(r.Context(), p.UserID, noteID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, note.Revision))
	writeJSON(w, r, http.StatusOK, note)
}

// --- Comments ---

func (s *Server) handleListNoteComments(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	limit, offset := parsePagination(r, 50)
	items, hasMore, err := s.notesSvc.ListComments(r.Context(), p.UserID, noteID, limit, offset)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeListJSON(w, r, items, hasMore, makeNextCursor(offset, len(items), hasMore))
}

func (s *Server) handleCreateNoteComment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	var req struct {
		ContentMd       string   `json:"contentMd"`
		ParentCommentID *string  `json:"parentCommentId"`
		AttachmentIDs   []string `json:"attachmentIds"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	c, err := s.notesSvc.CreateComment(r.Context(), p.UserID, noteID, req.ContentMd, req.ParentCommentID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, c)
}

func (s *Server) handleUpdateNoteComment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	commentID := chi.URLParam(r, "commentId")
	var req struct {
		ExpectedRevision int64  `json:"expectedRevision"`
		ContentMd        string `json:"contentMd"`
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
	c, err := s.notesSvc.UpdateComment(r.Context(), p.UserID, noteID, commentID, req.ContentMd, req.ExpectedRevision)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c)
}

func (s *Server) handleDeleteNoteComment(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	commentID := chi.URLParam(r, "commentId")
	if err := s.notesSvc.DeleteComment(r.Context(), p.UserID, noteID, commentID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// --- Links & Reactions ---

func (s *Server) handleGetNoteLinks(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	links, backlinks, err := s.notesSvc.GetNoteLinks(r.Context(), p.UserID, noteID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"links":     links,
		"backlinks": backlinks,
	})
}

func (s *Server) handleReplaceNoteLinks(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	var req struct {
		Links []notes.LinkInput `json:"links"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	links, backlinks, err := s.notesSvc.ReplaceNoteLinks(r.Context(), p.UserID, noteID, req.Links)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"links":     links,
		"backlinks": backlinks,
	})
}

func (s *Server) handleToggleNoteReaction(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	var req struct {
		Emoji string `json:"emoji"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	rx, err := s.notesSvc.ToggleNoteReaction(r.Context(), p.UserID, noteID, req.Emoji)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, rx)
}

func (s *Server) handleDeleteNoteReaction(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	reactionID := chi.URLParam(r, "reactionId")
	if err := s.notesSvc.DeleteNoteReaction(r.Context(), p.UserID, noteID, reactionID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// --- Shares ---

func (s *Server) handleListNoteShares(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	items, err := s.notesSvc.ListNoteShares(r.Context(), p.UserID, noteID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateNoteShare(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	var req struct {
		Enabled   *bool      `json:"enabled"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sh, err := s.notesSvc.CreateNoteShare(r.Context(), p.UserID, noteID, enabled, req.ExpiresAt)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, sh)
}

func (s *Server) handleUpdateNoteShare(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	shareID := chi.URLParam(r, "shareId")
	rawBody, err := readRawJSONBody(w, r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed request body.", nil)
		return
	}
	var req struct {
		Enabled   *bool      `json:"enabled"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if err := decodeRawJSON(rawBody, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	clearExp := false
	var rawMap map[string]json.RawMessage
	if json.Unmarshal(rawBody, &rawMap) == nil {
		if v, ok := rawMap["expiresAt"]; ok && strings.TrimSpace(string(v)) == "null" {
			clearExp = true
		}
	}
	sh, err := s.notesSvc.UpdateNoteShare(r.Context(), p.UserID, noteID, shareID, req.Enabled, req.ExpiresAt, clearExp)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, sh)
}

func (s *Server) handleRevokeNoteShare(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	noteID := chi.URLParam(r, "noteId")
	shareID := chi.URLParam(r, "shareId")
	if err := s.notesSvc.RevokeNoteShare(r.Context(), p.UserID, noteID, shareID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetPublicShare(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "shareToken")
	pub, err := s.notesSvc.GetPublicShare(r.Context(), token)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, pub)
}

// --- Tags, Tag Styles & Saved Filters ---

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.notesSvc.ListTags(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRenameTag(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		OldName string `json:"oldName"`
		NewName string `json:"newName"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	cnt, err := s.notesSvc.RenameTag(r.Context(), p.UserID, req.OldName, req.NewName)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]int{"updatedNotes": cnt})
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	tagID := chi.URLParam(r, "tagId")
	if err := s.notesSvc.DeleteTag(r.Context(), p.UserID, tagID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListTagStyles(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.notesSvc.ListTagStyles(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUpsertTagStyle(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req notes.UpsertTagStyleRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	st, err := s.notesSvc.UpsertTagStyle(r.Context(), p.UserID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleUpdateTagStyle(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	styleID := chi.URLParam(r, "styleId")
	var req notes.UpsertTagStyleRequest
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
	st, err := s.notesSvc.UpdateTagStyle(r.Context(), p.UserID, styleID, req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleDeleteTagStyle(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	styleID := chi.URLParam(r, "styleId")
	if err := s.notesSvc.DeleteTagStyle(r.Context(), p.UserID, styleID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListSavedFilters(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.notesSvc.ListSavedFilters(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateSavedFilter(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var req struct {
		Title      string `json:"title"`
		FilterExpr string `json:"filterExpr"`
		SortOrder  int    `json:"sortOrder"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	f, err := s.notesSvc.CreateSavedFilter(r.Context(), p.UserID, req.Title, req.FilterExpr, req.SortOrder)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, f)
}

func (s *Server) handleUpdateSavedFilter(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	filterID := chi.URLParam(r, "filterId")
	var req struct {
		ExpectedRevision int64   `json:"expectedRevision"`
		Title            *string `json:"title"`
		FilterExpr       *string `json:"filterExpr"`
		SortOrder        *int    `json:"sortOrder"`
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
	f, err := s.notesSvc.UpdateSavedFilter(r.Context(), p.UserID, filterID, req.ExpectedRevision, req.Title, req.FilterExpr, req.SortOrder)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, f)
}

func (s *Server) handleDeleteSavedFilter(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	filterID := chi.URLParam(r, "filterId")
	if err := s.notesSvc.DeleteSavedFilter(r.Context(), p.UserID, filterID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// --- Stats & Search ---

func (s *Server) handleCalendarStats(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	year, _ := strconv.Atoi(q.Get("year"))
	month, _ := strconv.Atoi(q.Get("month"))
	stats, err := s.notesSvc.GetCalendarStats(r.Context(), p.UserID, year, month, q.Get("from"), q.Get("to"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, stats)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	limit, _ := parsePagination(r, 30)
	hits, err := s.notesSvc.SearchAll(r.Context(), p.UserID, q.Get("q"), q.Get("types"), limit)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": hits})
}

// --- Admin Settings & Admin Users ---

func (s *Server) handleGetAdminSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.authSvc.GetAdminSettings(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleUpdateAdminSettings(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	var patch auth.AdminSettingsPatch
	if err := decodeJSON(w, r, &patch, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed or disallowed field in admin settings payload.", nil)
		return
	}
	st, err := s.authSvc.UpdateAdminSettings(r.Context(), p.UserID, patch)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleListAdminUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.authSvc.ListUsers(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateAdminUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Email       string `json:"email"`
		Role        string `json:"role"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	u, err := s.authSvc.CreateUser(r.Context(), req.Username, req.DisplayName, req.Email, req.Role, req.Password)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, u)
}

func (s *Server) handleGetAdminUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	u, err := s.authSvc.GetAdminUser(r.Context(), userID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u)
}

func (s *Server) handleUpdateAdminUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	var req struct {
		Role        *string `json:"role"`
		Status      *string `json:"status"`
		DisplayName *string `json:"displayName"`
		NewPassword *string `json:"newPassword"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	u, err := s.authSvc.UpdateAdminUser(r.Context(), userID, req.Role, req.Status, req.DisplayName, req.NewPassword)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u)
}

func readRawJSONBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
	return io.ReadAll(r.Body)
}

func decodeRawJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != nil && err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}

func marshalDataEnvelope(r *http.Request, data any) ([]byte, error) {
	return json.Marshal(dataEnvelope{
		Data: data,
		Meta: metaEnvelope{
			RequestID:  RequestIDFromContext(r.Context()),
			ServerTime: time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
}
