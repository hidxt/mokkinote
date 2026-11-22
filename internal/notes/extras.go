package notes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

type TagItemDTO struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	NoteCount       int     `json:"noteCount"`
	BackgroundColor *string `json:"backgroundColor"`
	BlurContent     bool    `json:"blurContent"`
}

type TagStyleDTO struct {
	ID              string    `json:"id"`
	Pattern         string    `json:"pattern"`
	IsRegex         bool      `json:"isRegex"`
	BackgroundColor string    `json:"backgroundColor"`
	BlurContent     bool      `json:"blurContent"`
	Revision        int64     `json:"revision"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type UpsertTagStyleRequest struct {
	ExpectedRevision int64  `json:"expectedRevision"`
	Pattern          string `json:"pattern"`
	IsRegex          bool   `json:"isRegex"`
	BackgroundColor  string `json:"backgroundColor"`
	BlurContent      bool   `json:"blurContent"`
}

type SavedFilterDTO struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	FilterExpr string    `json:"filterExpr"`
	SortOrder  int       `json:"sortOrder"`
	Revision   int64     `json:"revision"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type NoteShareDTO struct {
	ID         string     `json:"id"`
	ShareToken string     `json:"shareToken"`
	NoteID     string     `json:"noteId"`
	Enabled    bool       `json:"enabled"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

type PublicShareDTO struct {
	NoteID      string                 `json:"noteId"`
	Title       string                 `json:"title"`
	ContentMd   string                 `json:"contentMd"`
	Tags        []string               `json:"tags"`
	Attachments []AttachmentSummaryDTO `json:"attachments"`
	CreatedAt   time.Time              `json:"createdAt"`
	UpdatedAt   time.Time              `json:"updatedAt"`
}

type CalendarDayCountDTO struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type CalendarStatsDTO struct {
	Timezone string                `json:"timezone"`
	Days     []CalendarDayCountDTO `json:"days"`
}

type SearchHitDTO struct {
	EntityType  string    `json:"entityType"`
	EntityID    string    `json:"entityId"`
	Title       string    `json:"title"`
	Snippet     string    `json:"snippet"`
	MatchedTags []string  `json:"matchedTags"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// --- Tags ---

func (s *Service) ListTags(ctx context.Context, ownerID string) ([]TagItemDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT t.id, t.name,
		       (SELECT count(*) FROM note_tags nt JOIN notes n ON n.id = nt.note_id WHERE nt.tag_id = t.id AND n.deleted_at_ms IS NULL) AS cnt
		FROM tags t
		WHERE t.owner_id = ?
		ORDER BY t.name ASC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	styles, _ := s.loadActiveTagStyles(ctx, ownerID)
	out := make([]TagItemDTO, 0)
	for rows.Next() {
		var item TagItemDTO
		if err := rows.Scan(&item.ID, &item.Name, &item.NoteCount); err != nil {
			return nil, err
		}
		blur, bg := matchTagStyles([]string{item.Name}, styles)
		item.BlurContent = blur
		item.BackgroundColor = bg
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) RenameTag(ctx context.Context, ownerID, oldName, newName string) (int, error) {
	oldName = strings.Trim(strings.TrimPrefix(strings.TrimSpace(oldName), "#"), "/")
	newName = strings.Trim(strings.TrimPrefix(strings.TrimSpace(newName), "#"), "/")
	if oldName == "" || newName == "" || len(newName) > 128 {
		return 0, fmt.Errorf("%w: invalid tag name", auth.ErrValidation)
	}
	if oldName == newName {
		return 0, nil
	}

	nowMs := s.clock.Now().UnixMilli()
	updatedNotes := 0
	var lastSeq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var oldTagID string
		if err := conn.QueryRowContext(ctx, `SELECT id FROM tags WHERE owner_id = ? AND name = ?`, ownerID, oldName).Scan(&oldTagID); errors.Is(err, sql.ErrNoRows) {
			return auth.ErrNotFound
		} else if err != nil {
			return err
		}

		// Ensure destination tag row exists (merge if already exists, else rename in place).
		var targetTagID string
		err := conn.QueryRowContext(ctx, `SELECT id FROM tags WHERE owner_id = ? AND name = ?`, ownerID, newName).Scan(&targetTagID)
		if errors.Is(err, sql.ErrNoRows) {
			targetTagID = oldTagID
			if _, e := conn.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ?`, newName, oldTagID); e != nil {
				return e
			}
		} else if err == nil {
			if _, e := conn.ExecContext(ctx, `INSERT OR IGNORE INTO note_tags (note_id, tag_id) SELECT note_id, ? FROM note_tags WHERE tag_id = ?`, targetTagID, oldTagID); e != nil {
				return e
			}
			if _, e := conn.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, oldTagID); e != nil {
				return e
			}
		} else {
			return err
		}

		// Update Markdown content of affected notes.
		rows, err := conn.QueryContext(ctx, `
			SELECT n.id, n.content_md, n.revision FROM notes n
			JOIN note_tags nt ON nt.note_id = n.id
			WHERE nt.tag_id = ? AND n.owner_id = ?
		`, targetTagID, ownerID)
		if err != nil {
			return err
		}
		type noteRow struct {
			id      string
			content string
			rev     int64
		}
		var affected []noteRow
		for rows.Next() {
			var nr noteRow
			if e := rows.Scan(&nr.id, &nr.content, &nr.rev); e != nil {
				_ = rows.Close()
				return e
			}
			affected = append(affected, nr)
		}
		_ = rows.Close()

		for _, nr := range affected {
			replaced := ReplaceTagInMarkdown(nr.content, oldName, newName)
			if replaced == nr.content {
				continue
			}
			parsed := ParseMarkdown(replaced)
			newRev := nr.rev + 1
			if _, e := conn.ExecContext(ctx, `
				UPDATE notes SET content_md = ?, title = ?, revision = ?, updated_at_ms = ? WHERE id = ?
			`, replaced, parsed.Title, newRev, nowMs, nr.id); e != nil {
				return e
			}
			updatedNotes++
			lastSeq, _ = msync.AppendChangeTx(ctx, conn, ownerID, "note", nr.id, "UPSERT", newRev, nowMs)
		}
		lastSeq, err = msync.AppendChangeTx(ctx, conn, ownerID, "tag", targetTagID, "UPSERT", 1, nowMs)
		return err
	})
	if err != nil {
		return 0, err
	}
	if s.syncSvc != nil && lastSeq > 0 {
		s.syncSvc.Notify(ownerID, lastSeq, "tag", newName, "UPSERT", 1, nowMs)
	}
	return updatedNotes, nil
}

func (s *Service) DeleteTag(ctx context.Context, ownerID, tagID string) error {
	nowMs := s.clock.Now().UnixMilli()
	var seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, e := conn.ExecContext(ctx, `DELETE FROM tags WHERE id = ? AND owner_id = ?`, tagID, ownerID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return auth.ErrNotFound
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "tag", tagID, "DELETE", 1, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "tag", tagID, "DELETE", 1, nowMs)
	}
	return nil
}

// --- Tag Styles ---

func (s *Service) ListTagStyles(ctx context.Context, ownerID string) ([]TagStyleDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, pattern, is_regex, bg_color, blur_content, revision, created_at_ms, updated_at_ms
		FROM tag_styles
		WHERE owner_id = ? AND deleted_at_ms IS NULL
		ORDER BY created_at_ms ASC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TagStyleDTO, 0)
	for rows.Next() {
		var st TagStyleDTO
		var isRe, blur int
		var createdMs, updatedMs int64
		if err := rows.Scan(&st.ID, &st.Pattern, &isRe, &st.BackgroundColor, &blur, &st.Revision, &createdMs, &updatedMs); err != nil {
			return nil, err
		}
		st.IsRegex = isRe == 1
		st.BlurContent = blur == 1
		st.CreatedAt = time.UnixMilli(createdMs).UTC()
		st.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Service) UpsertTagStyle(ctx context.Context, ownerID string, req UpsertTagStyleRequest) (*TagStyleDTO, error) {
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" || len(pattern) > 128 {
		return nil, fmt.Errorf("%w: pattern must be 1..128 chars", auth.ErrValidation)
	}
	if req.IsRegex {
		if _, err := regexp.Compile(pattern); err != nil {
			return nil, fmt.Errorf("%w: invalid regex pattern: %v", auth.ErrValidation, err)
		}
	}
	bg := strings.TrimSpace(req.BackgroundColor)
	if len(bg) > 64 {
		return nil, fmt.Errorf("%w: backgroundColor too long", auth.ErrValidation)
	}

	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var dto TagStyleDTO
	var seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var existingID string
		var curRev, createdMs int64
		e := conn.QueryRowContext(ctx, `
			SELECT id, revision, created_at_ms FROM tag_styles WHERE owner_id = ? AND pattern = ?
		`, ownerID, pattern).Scan(&existingID, &curRev, &createdMs)
		if errors.Is(e, sql.ErrNoRows) {
			id := auth.NewUUIDv7()
			if _, e2 := conn.ExecContext(ctx, `
				INSERT INTO tag_styles (id, owner_id, pattern, is_regex, bg_color, blur_content, revision, created_at_ms, updated_at_ms)
				VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
			`, id, ownerID, pattern, boolInt(req.IsRegex), bg, boolInt(req.BlurContent), nowMs, nowMs); e2 != nil {
				return e2
			}
			dto = TagStyleDTO{
				ID: id, Pattern: pattern, IsRegex: req.IsRegex, BackgroundColor: bg, BlurContent: req.BlurContent,
				Revision: 1, CreatedAt: now, UpdatedAt: now,
			}
			var e2 error
			seq, e2 = msync.AppendChangeTx(ctx, conn, ownerID, "tag_style", id, "UPSERT", 1, nowMs)
			return e2
		}
		if e != nil {
			return e
		}
		newRev := curRev + 1
		if _, e2 := conn.ExecContext(ctx, `
			UPDATE tag_styles SET is_regex = ?, bg_color = ?, blur_content = ?, revision = ?, updated_at_ms = ?, deleted_at_ms = NULL
			WHERE id = ?
		`, boolInt(req.IsRegex), bg, boolInt(req.BlurContent), newRev, nowMs, existingID); e2 != nil {
			return e2
		}
		dto = TagStyleDTO{
			ID: existingID, Pattern: pattern, IsRegex: req.IsRegex, BackgroundColor: bg, BlurContent: req.BlurContent,
			Revision: newRev, CreatedAt: time.UnixMilli(createdMs).UTC(), UpdatedAt: now,
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "tag_style", existingID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "tag_style", dto.ID, "UPSERT", dto.Revision, nowMs)
	}
	return &dto, nil
}

func (s *Service) UpdateTagStyle(ctx context.Context, ownerID, styleID string, req UpsertTagStyleRequest) (*TagStyleDTO, error) {
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" || len(pattern) > 128 {
		return nil, fmt.Errorf("%w: pattern must be 1..128 chars", auth.ErrValidation)
	}
	if req.IsRegex {
		if _, err := regexp.Compile(pattern); err != nil {
			return nil, fmt.Errorf("%w: invalid regex pattern", auth.ErrValidation)
		}
	}
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var dto TagStyleDTO
	var seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var cur TagStyleDTO
		var isRe, blur int
		var createdMs, updatedMs int64
		e := conn.QueryRowContext(ctx, `
			SELECT id, pattern, is_regex, bg_color, blur_content, revision, created_at_ms, updated_at_ms
			FROM tag_styles WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL
		`, styleID, ownerID).Scan(&cur.ID, &cur.Pattern, &isRe, &cur.BackgroundColor, &blur, &cur.Revision, &createdMs, &updatedMs)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		cur.IsRegex = isRe == 1
		cur.BlurContent = blur == 1
		cur.CreatedAt = time.UnixMilli(createdMs).UTC()
		cur.UpdatedAt = time.UnixMilli(updatedMs).UTC()

		if req.ExpectedRevision > 0 && req.ExpectedRevision != cur.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "tag_style",
				EntityID:        styleID,
				ExpectedRev:     req.ExpectedRevision,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}
		newRev := cur.Revision + 1
		bg := strings.TrimSpace(req.BackgroundColor)
		if _, e2 := conn.ExecContext(ctx, `
			UPDATE tag_styles SET pattern = ?, is_regex = ?, bg_color = ?, blur_content = ?, revision = ?, updated_at_ms = ?
			WHERE id = ? AND revision = ?
		`, pattern, boolInt(req.IsRegex), bg, boolInt(req.BlurContent), newRev, nowMs, styleID, cur.Revision); e2 != nil {
			return e2
		}
		cur.Pattern = pattern
		cur.IsRegex = req.IsRegex
		cur.BackgroundColor = bg
		cur.BlurContent = req.BlurContent
		cur.Revision = newRev
		cur.UpdatedAt = now
		dto = cur
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "tag_style", styleID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "tag_style", styleID, "UPSERT", dto.Revision, nowMs)
	}
	return &dto, nil
}

func (s *Service) DeleteTagStyle(ctx context.Context, ownerID, styleID string) error {
	nowMs := s.clock.Now().UnixMilli()
	var seq, newRev int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var curRev int64
		e := conn.QueryRowContext(ctx, `SELECT revision FROM tag_styles WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL`, styleID, ownerID).Scan(&curRev)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		newRev = curRev + 1
		if _, e2 := conn.ExecContext(ctx, `UPDATE tag_styles SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ?`, nowMs, newRev, nowMs, styleID); e2 != nil {
			return e2
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "tag_style", styleID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "tag_style", styleID, "DELETE", newRev, nowMs)
	}
	return nil
}

// --- Saved Filters ---

func (s *Service) ListSavedFilters(ctx context.Context, ownerID string) ([]SavedFilterDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, title, filter_expr, sort_order, revision, created_at_ms, updated_at_ms
		FROM saved_filters WHERE owner_id = ? AND deleted_at_ms IS NULL
		ORDER BY sort_order ASC, created_at_ms ASC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SavedFilterDTO, 0)
	for rows.Next() {
		var f SavedFilterDTO
		var createdMs, updatedMs int64
		if err := rows.Scan(&f.ID, &f.Title, &f.FilterExpr, &f.SortOrder, &f.Revision, &createdMs, &updatedMs); err != nil {
			return nil, err
		}
		f.CreatedAt = time.UnixMilli(createdMs).UTC()
		f.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) CreateSavedFilter(ctx context.Context, ownerID, title, filterExpr string, sortOrder int) (*SavedFilterDTO, error) {
	title = strings.TrimSpace(title)
	filterExpr = strings.TrimSpace(filterExpr)
	if title == "" || filterExpr == "" {
		return nil, fmt.Errorf("%w: title and filterExpr are required", auth.ErrValidation)
	}
	id := auth.NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO saved_filters (id, owner_id, title, filter_expr, sort_order, revision, created_at_ms, updated_at_ms)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)
		`, id, ownerID, title, filterExpr, sortOrder, nowMs, nowMs); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "saved_filter", id, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "saved_filter", id, "UPSERT", 1, nowMs)
	}
	return &SavedFilterDTO{
		ID: id, Title: title, FilterExpr: filterExpr, SortOrder: sortOrder, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (s *Service) UpdateSavedFilter(ctx context.Context, ownerID, filterID string, expectedRev int64, title, filterExpr *string, sortOrder *int) (*SavedFilterDTO, error) {
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var dto SavedFilterDTO
	var seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var cur SavedFilterDTO
		var createdMs, updatedMs int64
		e := conn.QueryRowContext(ctx, `
			SELECT id, title, filter_expr, sort_order, revision, created_at_ms, updated_at_ms
			FROM saved_filters WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL
		`, filterID, ownerID).Scan(&cur.ID, &cur.Title, &cur.FilterExpr, &cur.SortOrder, &cur.Revision, &createdMs, &updatedMs)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		cur.CreatedAt = time.UnixMilli(createdMs).UTC()
		cur.UpdatedAt = time.UnixMilli(updatedMs).UTC()

		if expectedRev > 0 && expectedRev != cur.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "saved_filter",
				EntityID:        filterID,
				ExpectedRev:     expectedRev,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}
		if title != nil && strings.TrimSpace(*title) != "" {
			cur.Title = strings.TrimSpace(*title)
		}
		if filterExpr != nil && strings.TrimSpace(*filterExpr) != "" {
			cur.FilterExpr = strings.TrimSpace(*filterExpr)
		}
		if sortOrder != nil {
			cur.SortOrder = *sortOrder
		}
		cur.Revision++
		cur.UpdatedAt = now
		if _, e2 := conn.ExecContext(ctx, `
			UPDATE saved_filters SET title = ?, filter_expr = ?, sort_order = ?, revision = ?, updated_at_ms = ?
			WHERE id = ? AND revision = ?
		`, cur.Title, cur.FilterExpr, cur.SortOrder, cur.Revision, nowMs, filterID, cur.Revision-1); e2 != nil {
			return e2
		}
		dto = cur
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "saved_filter", filterID, "UPSERT", cur.Revision, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "saved_filter", filterID, "UPSERT", dto.Revision, nowMs)
	}
	return &dto, nil
}

func (s *Service) DeleteSavedFilter(ctx context.Context, ownerID, filterID string) error {
	nowMs := s.clock.Now().UnixMilli()
	var seq, newRev int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var curRev int64
		e := conn.QueryRowContext(ctx, `SELECT revision FROM saved_filters WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL`, filterID, ownerID).Scan(&curRev)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		newRev = curRev + 1
		if _, e2 := conn.ExecContext(ctx, `UPDATE saved_filters SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ?`, nowMs, newRev, nowMs, filterID); e2 != nil {
			return e2
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "saved_filter", filterID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "saved_filter", filterID, "DELETE", newRev, nowMs)
	}
	return nil
}

// --- Shares (SEC-04 strict isolation) ---

func (s *Service) ListNoteShares(ctx context.Context, ownerID, noteID string) ([]NoteShareDTO, error) {
	if _, err := scanSingleNote(ctx, s.store.Reader(), ownerID, noteID); err != nil {
		return nil, err
	}
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, token, note_id, enabled, expires_at_ms, revoked_at_ms, created_at_ms, updated_at_ms
		FROM note_shares WHERE note_id = ? AND creator_id = ? AND revoked_at_ms IS NULL
		ORDER BY created_at_ms DESC
	`, noteID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NoteShareDTO, 0)
	for rows.Next() {
		item, err := scanShareRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) CreateNoteShare(ctx context.Context, ownerID, noteID string, enabled bool, expiresAt *time.Time) (*NoteShareDTO, error) {
	token, err := auth.GenerateOpaqueToken("mkn_sh_", 24)
	if err != nil {
		return nil, err
	}
	id := auth.NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var expArg any
	if expiresAt != nil {
		expArg = expiresAt.UTC().UnixMilli()
	}
	var seq int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return auth.ErrNotFound
		}
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO note_shares (id, token, note_id, creator_id, enabled, expires_at_ms, created_at_ms, updated_at_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, id, token, noteID, ownerID, boolInt(enabled), expArg, nowMs, nowMs); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_share", id, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_share", id, "UPSERT", 1, nowMs)
	}
	return &NoteShareDTO{
		ID: id, ShareToken: token, NoteID: noteID, Enabled: enabled, ExpiresAt: expiresAt, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (s *Service) UpdateNoteShare(ctx context.Context, ownerID, noteID, shareID string, enabled *bool, expiresAt *time.Time, clearExpires bool) (*NoteShareDTO, error) {
	nowMs := s.clock.Now().UnixMilli()
	var dto NoteShareDTO
	var seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		row := conn.QueryRowContext(ctx, `
			SELECT id, token, note_id, enabled, expires_at_ms, revoked_at_ms, created_at_ms, updated_at_ms
			FROM note_shares WHERE id = ? AND note_id = ? AND creator_id = ? AND revoked_at_ms IS NULL
		`, shareID, noteID, ownerID)
		cur, err := scanShareRow(row)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if err != nil {
			return err
		}
		if enabled != nil {
			cur.Enabled = *enabled
		}
		if clearExpires {
			cur.ExpiresAt = nil
		} else if expiresAt != nil {
			t := expiresAt.UTC()
			cur.ExpiresAt = &t
		}
		var expArg any
		if cur.ExpiresAt != nil {
			expArg = cur.ExpiresAt.UnixMilli()
		}
		if _, e := conn.ExecContext(ctx, `
			UPDATE note_shares SET enabled = ?, expires_at_ms = ?, updated_at_ms = ? WHERE id = ?
		`, boolInt(cur.Enabled), expArg, nowMs, shareID); e != nil {
			return e
		}
		cur.UpdatedAt = time.UnixMilli(nowMs).UTC()
		dto = cur
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_share", shareID, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_share", shareID, "UPSERT", 1, nowMs)
	}
	return &dto, nil
}

func (s *Service) RevokeNoteShare(ctx context.Context, ownerID, noteID, shareID string) error {
	nowMs := s.clock.Now().UnixMilli()
	var seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, e := conn.ExecContext(ctx, `
			UPDATE note_shares SET enabled = 0, revoked_at_ms = ?, updated_at_ms = ?
			WHERE id = ? AND note_id = ? AND creator_id = ? AND revoked_at_ms IS NULL
		`, nowMs, nowMs, shareID, noteID, ownerID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return auth.ErrNotFound
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_share", shareID, "DELETE", 1, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_share", shareID, "DELETE", 1, nowMs)
	}
	return nil
}

// GetPublicShare serves GET /api/v1/public/shares/{shareToken} with strict SEC-04 isolation:
// ONLY returns active, non-expired, non-revoked shares for non-deleted notes, exposing ONLY direct note attachments (never comments or author PII).
func (s *Service) GetPublicShare(ctx context.Context, shareToken string) (*PublicShareDTO, error) {
	shareToken = strings.TrimSpace(shareToken)
	if shareToken == "" {
		return nil, auth.ErrNotFound
	}
	nowMs := s.clock.Now().UnixMilli()
	var noteID, title, contentMd string
	var createdMs, updatedMs int64
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT n.id, n.title, n.content_md, n.created_at_ms, n.updated_at_ms
		FROM note_shares sh
		JOIN notes n ON n.id = sh.note_id
		WHERE sh.token = ?
		  AND sh.enabled = 1
		  AND sh.revoked_at_ms IS NULL
		  AND (sh.expires_at_ms IS NULL OR sh.expires_at_ms > ?)
		  AND n.deleted_at_ms IS NULL
		  AND n.archived = 0
	`, shareToken, nowMs).Scan(&noteID, &title, &contentMd, &createdMs, &updatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	// Direct tags of the shared note only.
	tRows, err := s.store.Reader().QueryContext(ctx, `
		SELECT t.name FROM note_tags nt JOIN tags t ON t.id = nt.tag_id WHERE nt.note_id = ? ORDER BY t.name ASC
	`, noteID)
	if err != nil {
		return nil, err
	}
	tags := make([]string, 0)
	for tRows.Next() {
		var name string
		if e := tRows.Scan(&name); e == nil {
			tags = append(tags, name)
		}
	}
	_ = tRows.Close()

	// Direct attachments of the shared note ONLY (never comment attachments or other notes' attachments).
	atts, err := s.listDirectNoteAttachments(ctx, noteID)
	if err != nil {
		return nil, err
	}
	for i := range atts {
		atts[i].ContentURL = "/api/v1/attachments/" + atts[i].ID + "/content?share_token=" + shareToken
	}

	return &PublicShareDTO{
		NoteID:      noteID,
		Title:       title,
		ContentMd:   contentMd,
		Tags:        tags,
		Attachments: atts,
		CreatedAt:   time.UnixMilli(createdMs).UTC(),
		UpdatedAt:   time.UnixMilli(updatedMs).UTC(),
	}, nil
}

// ValidateShareAttachmentAccess returns true ONLY if shareToken is active & unexpired
// AND attachmentID is directly linked in note_attachments for that exact shared note (SEC-04).
func (s *Service) ValidateShareAttachmentAccess(ctx context.Context, shareToken, attachmentID string) (bool, error) {
	shareToken = strings.TrimSpace(shareToken)
	attachmentID = strings.TrimSpace(attachmentID)
	if shareToken == "" || attachmentID == "" {
		return false, nil
	}
	nowMs := s.clock.Now().UnixMilli()
	var matched int
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT count(*)
		FROM note_shares sh
		JOIN notes n ON n.id = sh.note_id
		JOIN note_attachments na ON na.note_id = n.id
		WHERE sh.token = ?
		  AND na.attachment_id = ?
		  AND sh.enabled = 1
		  AND sh.revoked_at_ms IS NULL
		  AND (sh.expires_at_ms IS NULL OR sh.expires_at_ms > ?)
		  AND n.deleted_at_ms IS NULL
		  AND n.archived = 0
	`, shareToken, attachmentID, nowMs).Scan(&matched)
	if err != nil {
		return false, err
	}
	return matched > 0, nil
}

// --- Calendar Stats (Instance IANA Timezone) & Unified Search ---

func (s *Service) GetCalendarStats(ctx context.Context, ownerID string, year, month int, fromStr, toStr string) (*CalendarStatsDTO, error) {
	tzName := "UTC"
	if s.authSvc != nil {
		tzName = s.authSvc.GetInstanceTimezone(ctx)
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		tzName = "UTC"
		loc = time.UTC
	}

	var startMs, endMs int64
	if fromStr != "" || toStr != "" {
		if fromStr != "" {
			t, err := time.ParseInLocation("2006-01-02", fromStr, loc)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid from date", auth.ErrValidation)
			}
			startMs = t.UnixMilli()
		}
		if toStr != "" {
			t, err := time.ParseInLocation("2006-01-02", toStr, loc)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid to date", auth.ErrValidation)
			}
			endMs = t.AddDate(0, 0, 1).UnixMilli()
		}
	} else if year > 0 {
		if month >= 1 && month <= 12 {
			start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, loc)
			startMs = start.UnixMilli()
			endMs = start.AddDate(0, 1, 0).UnixMilli()
		} else {
			start := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
			startMs = start.UnixMilli()
			endMs = start.AddDate(1, 0, 0).UnixMilli()
		}
	}

	where := []string{"owner_id = ?", "deleted_at_ms IS NULL"}
	args := []any{ownerID}
	if startMs > 0 {
		where = append(where, "display_time_ms >= ?")
		args = append(args, startMs)
	}
	if endMs > 0 {
		where = append(where, "display_time_ms < ?")
		args = append(args, endMs)
	}

	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT display_time_ms FROM notes WHERE `+strings.Join(where, " AND ")+`
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var ms int64
		if err := rows.Scan(&ms); err != nil {
			return nil, err
		}
		dayKey := time.UnixMilli(ms).In(loc).Format("2006-01-02")
		counts[dayKey]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	dates := make([]string, 0, len(counts))
	for d := range counts {
		dates = append(dates, d)
	}
	slices.Sort(dates)
	days := make([]CalendarDayCountDTO, 0, len(dates))
	for _, d := range dates {
		days = append(days, CalendarDayCountDTO{Date: d, Count: counts[d]})
	}
	return &CalendarStatsDTO{
		Timezone: tzName,
		Days:     days,
	}, nil
}

// SearchAll performs safe parameterized full-text search across notes (FTS5) and mindmaps (SEC-01).
func (s *Service) SearchAll(ctx context.Context, ownerID, query, typesCSV string, limit int) ([]SearchHitDTO, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("%w: q is required", auth.ErrValidation)
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}

	wantNotes, wantMindmaps := true, true
	if strings.TrimSpace(typesCSV) != "" {
		wantNotes, wantMindmaps = false, false
		for _, p := range strings.Split(typesCSV, ",") {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "note":
				wantNotes = true
			case "mindmap":
				wantMindmaps = true
			}
		}
	}

	hits := make([]SearchHitDTO, 0)
	if wantNotes {
		ftsExpr := BuildSafeFTS5Query(query)
		var rows *sql.Rows
		var err error
		if ftsExpr != "" {
			rows, err = s.store.Reader().QueryContext(ctx, `
				SELECT n.id, n.title, snippet(notes_fts, 2, '[', ']', '...', 24), n.updated_at_ms
				FROM notes_fts
				JOIN notes n ON n.id = notes_fts.note_id
				WHERE notes_fts MATCH ? AND n.owner_id = ? AND n.deleted_at_ms IS NULL
				ORDER BY bm25(notes_fts), n.updated_at_ms DESC
				LIMIT ?
			`, ftsExpr, ownerID, limit)
		} else {
			like := "%" + escapeLike(query) + "%"
			rows, err = s.store.Reader().QueryContext(ctx, `
				SELECT id, title, substr(content_md, 1, 160), updated_at_ms
				FROM notes
				WHERE owner_id = ? AND deleted_at_ms IS NULL AND (title LIKE ? ESCAPE '\' OR content_md LIKE ? ESCAPE '\')
				ORDER BY updated_at_ms DESC
				LIMIT ?
			`, ownerID, like, like, limit)
		}
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h SearchHitDTO
			var updatedMs int64
			if e := rows.Scan(&h.EntityID, &h.Title, &h.Snippet, &updatedMs); e == nil {
				h.EntityType = "note"
				h.MatchedTags = []string{}
				h.UpdatedAt = time.UnixMilli(updatedMs).UTC()
				hits = append(hits, h)
			}
		}
		_ = rows.Close()
	}

	if wantMindmaps && len(hits) < limit {
		like := "%" + escapeLike(query) + "%"
		rows, err := s.store.Reader().QueryContext(ctx, `
			SELECT id, title, substr(search_text, 1, 160), updated_at_ms
			FROM mindmaps
			WHERE owner_id = ? AND deleted_at_ms IS NULL AND (title LIKE ? ESCAPE '\' OR search_text LIKE ? ESCAPE '\')
			ORDER BY updated_at_ms DESC
			LIMIT ?
		`, ownerID, like, like, limit-len(hits))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h SearchHitDTO
			var updatedMs int64
			if e := rows.Scan(&h.EntityID, &h.Title, &h.Snippet, &updatedMs); e == nil {
				h.EntityType = "mindmap"
				h.MatchedTags = []string{}
				h.UpdatedAt = time.UnixMilli(updatedMs).UTC()
				hits = append(hits, h)
			}
		}
		_ = rows.Close()
	}

	return hits, nil
}

func scanShareRow(sc rowScanner) (NoteShareDTO, error) {
	var item NoteShareDTO
	var enabled int
	var expMs, revMs sql.NullInt64
	var createdMs, updatedMs int64
	if err := sc.Scan(&item.ID, &item.ShareToken, &item.NoteID, &enabled, &expMs, &revMs, &createdMs, &updatedMs); err != nil {
		return NoteShareDTO{}, err
	}
	item.Enabled = enabled == 1
	item.CreatedAt = time.UnixMilli(createdMs).UTC()
	item.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	if expMs.Valid {
		t := time.UnixMilli(expMs.Int64).UTC()
		item.ExpiresAt = &t
	}
	if revMs.Valid {
		t := time.UnixMilli(revMs.Int64).UTC()
		item.RevokedAt = &t
	}
	return item, nil
}
