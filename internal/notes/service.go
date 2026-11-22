package notes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const MaxNoteContentBytes = 1 << 20 // 1 MiB hard safety cap (configurable lower via note_policy)

var (
	ErrPayloadTooLarge = errors.New("note content exceeds maximum allowed length")
)

type NoteLocation struct {
	Placeholder string  `json:"placeholder,omitempty"`
	Latitude    float64 `json:"latitude,omitempty"`
	Longitude   float64 `json:"longitude,omitempty"`
}

type NoteProperties struct {
	HasLink            bool `json:"hasLink"`
	HasTaskList        bool `json:"hasTaskList"`
	HasCode            bool `json:"hasCode"`
	HasIncompleteTasks bool `json:"hasIncompleteTasks"`
}

type NoteDTO struct {
	ID               string         `json:"id"`
	LegacyUID        *string        `json:"legacyUid"`
	OwnerID          string         `json:"ownerId"`
	Title            string         `json:"title"`
	ContentMd        string         `json:"contentMd"`
	Status           string         `json:"status"`
	Visibility       string         `json:"visibility"`
	IsPinned         bool           `json:"isPinned"`
	Tags             []string       `json:"tags"`
	BlurContent      bool           `json:"blurContent"`
	TagBgColor       *string        `json:"tagBgColor"`
	Properties       NoteProperties `json:"properties"`
	Location         *NoteLocation  `json:"location"`
	AttachmentIDs    []string       `json:"attachmentIds"`
	LinkedMindmapIDs []string       `json:"linkedMindmapIds"`
	CommentCount     int            `json:"commentCount"`
	Revision         int64          `json:"revision"`
	CreatedAt        time.Time      `json:"createdAt"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	DeletedAt        *time.Time     `json:"deletedAt"`
}

type AttachmentSummaryDTO struct {
	ID              string  `json:"id"`
	LegacyUID       *string `json:"legacyUid"`
	Filename        string  `json:"filename"`
	MimeType        string  `json:"mimeType"`
	PlainSizeBytes  int64   `json:"plainSizeBytes"`
	EncryptionState string  `json:"encryptionState"`
	BlobStatus      string  `json:"blobStatus"`
	ContentURL      string  `json:"contentUrl"`
}

type NoteLinkItemDTO struct {
	SourceNoteID string `json:"sourceNoteId"`
	TargetNoteID string `json:"targetNoteId"`
	LinkType     string `json:"linkType"`
	TargetTitle  string `json:"targetTitle"`
	TargetStatus string `json:"targetStatus"`
}

type LinkedMindmapSummaryDTO struct {
	MindmapID string `json:"mindmapId"`
	Title     string `json:"title"`
	NodeID    string `json:"nodeId"`
	NodeText  string `json:"nodeText"`
}

type ReactionDTO struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Emoji     string    `json:"emoji"`
	CreatedAt time.Time `json:"createdAt"`
}

type NoteDetailDTO struct {
	NoteDTO
	Attachments    []AttachmentSummaryDTO    `json:"attachments"`
	Links          []NoteLinkItemDTO         `json:"links"`
	Backlinks      []NoteLinkItemDTO         `json:"backlinks"`
	LinkedMindmaps []LinkedMindmapSummaryDTO `json:"linkedMindmaps"`
	Reactions      []ReactionDTO             `json:"reactions"`
}

type CommentDTO struct {
	ID              string     `json:"id"`
	NoteID          string     `json:"noteId"`
	AuthorID        string     `json:"authorId"`
	ParentCommentID *string    `json:"parentCommentId"`
	ContentMd       string     `json:"contentMd"`
	AttachmentIDs   []string   `json:"attachmentIds"`
	Revision        int64      `json:"revision"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	DeletedAt       *time.Time `json:"deletedAt"`
}

type CreateNoteRequest struct {
	ContentMd        string        `json:"contentMd"`
	Visibility       string        `json:"visibility"`
	IsPinned         bool          `json:"isPinned"`
	Location         *NoteLocation `json:"location"`
	AttachmentIDs    []string      `json:"attachmentIds"`
	LinkedNoteIDs    []string      `json:"linkedNoteIds"`
	Tags             []string      `json:"tags"`
	CreatedAt        *time.Time    `json:"createdAt"`
	ClientMutationID string        `json:"clientMutationId"`
}

type UpdateNoteRequest struct {
	ExpectedRevision int64         `json:"expectedRevision"`
	ContentMd        *string       `json:"contentMd"`
	Visibility       *string       `json:"visibility"`
	IsPinned         *bool         `json:"isPinned"`
	Status           *string       `json:"status"`
	Location         *NoteLocation `json:"location"`
	ClearLocation    bool          `json:"-"`
	AttachmentIDs    []string      `json:"attachmentIds"`
	HasAttachments   bool          `json:"-"`
	LinkedNoteIDs    []string      `json:"linkedNoteIds"`
	HasLinkedNotes   bool          `json:"-"`
	Tags             []string      `json:"tags"`
	HasTags          bool          `json:"-"`
	CreatedAt        *time.Time    `json:"createdAt"`
	ClientMutationID string        `json:"clientMutationId"`
}

type ListNotesFilter struct {
	Status             string
	Visibility         string
	Tag                string
	Pinned             *bool
	HasAttachments     *bool
	HasIncompleteTasks *bool
	DateFrom           string
	DateTo             string
	Query              string
	OrderBy            string
	OrderDir           string
	Limit              int
	Offset             int
}

type LinkInput struct {
	TargetNoteID string `json:"targetNoteId"`
	LinkType     string `json:"linkType"`
}

// Service manages notes, comments, links, tags, styles, reactions, shares, saved filters, calendar stats, and search.
type Service struct {
	store   *db.Store
	authSvc *auth.Service
	syncSvc *msync.Service
	clock   auth.Clock
}

func NewService(store *db.Store, authSvc *auth.Service, syncSvc *msync.Service, clock auth.Clock) *Service {
	if clock == nil {
		clock = auth.RealClock{}
	}
	return &Service{
		store:   store,
		authSvc: authSvc,
		syncSvc: syncSvc,
		clock:   clock,
	}
}

func (s *Service) CreateNote(ctx context.Context, ownerID string, req CreateNoteRequest) (*NoteDTO, error) {
	if len(req.ContentMd) > s.maxContentBytes(ctx) {
		return nil, ErrPayloadTooLarge
	}
	vis, err := normalizeVisibility(req.Visibility, "PRIVATE")
	if err != nil {
		return nil, err
	}
	parsed := ParseMarkdown(req.ContentMd)
	allTags := mergeTags(parsed.Tags, req.Tags)

	var locJSON any
	if req.Location != nil {
		b, err := json.Marshal(req.Location)
		if err != nil {
			return nil, err
		}
		locJSON = string(b)
	}

	id := auth.NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	displayMs := nowMs
	createdMs := nowMs
	if req.CreatedAt != nil && !req.CreatedAt.IsZero() {
		displayMs = req.CreatedAt.UTC().UnixMilli()
		createdMs = displayMs
	}

	var seq int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO notes (
				id, owner_id, content_md, title, visibility, pinned, archived,
				has_tasks, has_incomplete_tasks, has_code, has_links, location_json,
				revision, display_time_ms, created_at_ms, updated_at_ms
			) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, 1, ?, ?, ?)
		`, id, ownerID, req.ContentMd, parsed.Title, vis, boolInt(req.IsPinned),
			boolInt(parsed.HasTasks), boolInt(parsed.HasIncompleteTasks), boolInt(parsed.HasCode), boolInt(parsed.HasLinks),
			locJSON, displayMs, createdMs, nowMs); e != nil {
			return e
		}

		if e := syncNoteTagsTx(ctx, conn, ownerID, id, allTags, nowMs); e != nil {
			return e
		}
		if len(req.AttachmentIDs) > 0 {
			if e := syncNoteAttachmentsTx(ctx, conn, ownerID, id, req.AttachmentIDs, nowMs); e != nil {
				return e
			}
		}
		if len(req.LinkedNoteIDs) > 0 {
			links := make([]LinkInput, 0, len(req.LinkedNoteIDs))
			for _, tid := range req.LinkedNoteIDs {
				links = append(links, LinkInput{TargetNoteID: tid, LinkType: "REFERENCE"})
			}
			if e := syncNoteLinksTx(ctx, conn, ownerID, id, links, nowMs); e != nil {
				return e
			}
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note", id, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note", id, "UPSERT", 1, nowMs)
	}
	return s.GetNote(ctx, ownerID, id)
}

func (s *Service) ListNotes(ctx context.Context, ownerID string, f ListNotesFilter) ([]NoteDTO, bool, error) {
	if f.Limit <= 0 {
		f.Limit = 30
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"n.owner_id = ?"}
	args := []any{ownerID}

	switch strings.ToLower(strings.TrimSpace(f.Status)) {
	case "", "active":
		where = append(where, "n.deleted_at_ms IS NULL AND n.archived = 0")
	case "archived":
		where = append(where, "n.deleted_at_ms IS NULL AND n.archived = 1")
	case "deleted":
		where = append(where, "n.deleted_at_ms IS NOT NULL")
	default:
		return nil, false, fmt.Errorf("%w: invalid status %q", auth.ErrValidation, f.Status)
	}

	if strings.TrimSpace(f.Visibility) != "" {
		v, err := normalizeVisibility(f.Visibility, "")
		if err != nil {
			return nil, false, err
		}
		where = append(where, "n.visibility = ?")
		args = append(args, v)
	}

	if f.Pinned != nil {
		where = append(where, "n.pinned = ?")
		args = append(args, boolInt(*f.Pinned))
	}

	if f.HasIncompleteTasks != nil {
		where = append(where, "n.has_incomplete_tasks = ?")
		args = append(args, boolInt(*f.HasIncompleteTasks))
	}

	if f.HasAttachments != nil {
		if *f.HasAttachments {
			where = append(where, "EXISTS (SELECT 1 FROM note_attachments na WHERE na.note_id = n.id)")
		} else {
			where = append(where, "NOT EXISTS (SELECT 1 FROM note_attachments na WHERE na.note_id = n.id)")
		}
	}

	if tag := strings.TrimPrefix(strings.TrimSpace(f.Tag), "#"); tag != "" {
		where = append(where, `EXISTS (
			SELECT 1 FROM note_tags nt
			JOIN tags t ON t.id = nt.tag_id
			WHERE nt.note_id = n.id AND t.owner_id = ? AND (t.name = ? OR t.name LIKE ? ESCAPE '\')
		)`)
		args = append(args, ownerID, tag, escapeLike(tag)+"/%")
	}

	tzLoc := s.loadInstanceLocation(ctx)
	if df := strings.TrimSpace(f.DateFrom); df != "" {
		t, err := time.ParseInLocation("2006-01-02", df, tzLoc)
		if err != nil {
			return nil, false, fmt.Errorf("%w: invalid date_from %q", auth.ErrValidation, df)
		}
		where = append(where, "n.display_time_ms >= ?")
		args = append(args, t.UnixMilli())
	}
	if dt := strings.TrimSpace(f.DateTo); dt != "" {
		t, err := time.ParseInLocation("2006-01-02", dt, tzLoc)
		if err != nil {
			return nil, false, fmt.Errorf("%w: invalid date_to %q", auth.ErrValidation, dt)
		}
		where = append(where, "n.display_time_ms < ?")
		args = append(args, t.AddDate(0, 0, 1).UnixMilli())
	}

	if q := strings.TrimSpace(f.Query); q != "" {
		ftsExpr := BuildSafeFTS5Query(q)
		if ftsExpr != "" {
			where = append(where, "n.id IN (SELECT note_id FROM notes_fts WHERE notes_fts MATCH ?)")
			args = append(args, ftsExpr)
		} else {
			like := "%" + escapeLike(q) + "%"
			where = append(where, "(n.title LIKE ? ESCAPE '\\' OR n.content_md LIKE ? ESCAPE '\\')")
			args = append(args, like, like)
		}
	}

	dir := "DESC"
	if strings.EqualFold(strings.TrimSpace(f.OrderDir), "asc") {
		dir = "ASC"
	}
	var orderClause string
	switch strings.ToLower(strings.TrimSpace(f.OrderBy)) {
	case "", "pinned_updated":
		orderClause = fmt.Sprintf("n.pinned DESC, n.display_time_ms %s, n.id %s", dir, dir)
	case "updated_at":
		orderClause = fmt.Sprintf("n.updated_at_ms %s, n.id %s", dir, dir)
	case "created_at":
		orderClause = fmt.Sprintf("n.created_at_ms %s, n.id %s", dir, dir)
	default:
		return nil, false, fmt.Errorf("%w: invalid order_by %q", auth.ErrValidation, f.OrderBy)
	}

	args = append(args, f.Limit+1, f.Offset)
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT n.id, n.legacy_uid, n.owner_id, n.title, n.content_md, n.visibility,
		       n.pinned, n.archived, n.has_tasks, n.has_incomplete_tasks, n.has_code, n.has_links,
		       n.location_json, n.revision, n.created_at_ms, n.updated_at_ms, n.deleted_at_ms,
		       (SELECT count(*) FROM note_comments c WHERE c.note_id = n.id AND c.deleted_at_ms IS NULL) AS comment_cnt
		FROM notes n
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY `+orderClause+`
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	styles, _ := s.loadActiveTagStyles(ctx, ownerID)
	out := make([]NoteDTO, 0)
	hasMore := false
	for rows.Next() {
		item, err := scanNoteRow(rows)
		if err != nil {
			return nil, false, err
		}
		if len(out) == f.Limit {
			hasMore = true
			break
		}
		if err := s.hydrateNoteSummary(ctx, &item, styles); err != nil {
			return nil, false, err
		}
		out = append(out, item)
	}
	return out, hasMore, rows.Err()
}

func (s *Service) GetNote(ctx context.Context, ownerID, noteID string) (*NoteDTO, error) {
	item, err := scanSingleNote(ctx, s.store.Reader(), ownerID, noteID)
	if err != nil {
		return nil, err
	}
	styles, _ := s.loadActiveTagStyles(ctx, ownerID)
	if err := s.hydrateNoteSummary(ctx, item, styles); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *Service) GetNoteDetail(ctx context.Context, ownerID, noteID string) (*NoteDetailDTO, error) {
	note, err := s.GetNote(ctx, ownerID, noteID)
	if err != nil {
		return nil, err
	}
	atts, err := s.listDirectNoteAttachments(ctx, noteID)
	if err != nil {
		return nil, err
	}
	links, backlinks, err := s.GetNoteLinks(ctx, ownerID, noteID)
	if err != nil {
		return nil, err
	}
	linkedMaps, err := s.listLinkedMindmapsForNote(ctx, ownerID, noteID)
	if err != nil {
		return nil, err
	}
	reactions, err := s.listReactions(ctx, "NOTE", noteID)
	if err != nil {
		return nil, err
	}
	return &NoteDetailDTO{
		NoteDTO:        *note,
		Attachments:    atts,
		Links:          links,
		Backlinks:      backlinks,
		LinkedMindmaps: linkedMaps,
		Reactions:      reactions,
	}, nil
}

func (s *Service) UpdateNote(ctx context.Context, ownerID, noteID string, req UpdateNoteRequest) (*NoteDTO, error) {
	if req.ContentMd != nil && len(*req.ContentMd) > s.maxContentBytes(ctx) {
		return nil, ErrPayloadTooLarge
	}
	if req.Visibility != nil {
		if _, err := normalizeVisibility(*req.Visibility, ""); err != nil {
			return nil, err
		}
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if st != "active" && st != "archived" {
			return nil, fmt.Errorf("%w: status must be active or archived", auth.ErrValidation)
		}
	}

	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64
	styles, _ := s.loadActiveTagStyles(ctx, ownerID)

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return auth.ErrNotFound
		}
		if req.ExpectedRevision > 0 && req.ExpectedRevision != cur.Revision {
			_ = s.hydrateNoteSummaryTx(ctx, conn, cur, styles)
			return &auth.RevisionConflictError{
				EntityType:      "note",
				EntityID:        noteID,
				ExpectedRev:     req.ExpectedRevision,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}

		contentMd := cur.ContentMd
		if req.ContentMd != nil {
			contentMd = *req.ContentMd
		}
		parsed := ParseMarkdown(contentMd)

		vis := strings.ToUpper(cur.Visibility)
		if req.Visibility != nil {
			vis, _ = normalizeVisibility(*req.Visibility, vis)
		}
		pinned := boolInt(cur.IsPinned)
		if req.IsPinned != nil {
			pinned = boolInt(*req.IsPinned)
		}
		archived := 0
		if cur.Status == "archived" {
			archived = 1
		}
		if req.Status != nil {
			if strings.EqualFold(*req.Status, "archived") {
				archived = 1
			} else {
				archived = 0
			}
		}

		var locJSON any
		if cur.Location != nil {
			b, _ := json.Marshal(cur.Location)
			locJSON = string(b)
		}
		if req.ClearLocation {
			locJSON = nil
		} else if req.Location != nil {
			b, _ := json.Marshal(req.Location)
			locJSON = string(b)
		}

		displayMs := cur.CreatedAt.UnixMilli()
		if req.CreatedAt != nil && !req.CreatedAt.IsZero() {
			displayMs = req.CreatedAt.UTC().UnixMilli()
		}

		newRev = cur.Revision + 1
		res, e := conn.ExecContext(ctx, `
			UPDATE notes
			SET content_md = ?, title = ?, visibility = ?, pinned = ?, archived = ?,
			    has_tasks = ?, has_incomplete_tasks = ?, has_code = ?, has_links = ?,
			    location_json = ?, display_time_ms = ?, revision = ?, updated_at_ms = ?
			WHERE id = ? AND owner_id = ? AND revision = ?
		`, contentMd, parsed.Title, vis, pinned, archived,
			boolInt(parsed.HasTasks), boolInt(parsed.HasIncompleteTasks), boolInt(parsed.HasCode), boolInt(parsed.HasLinks),
			locJSON, displayMs, newRev, nowMs, noteID, ownerID, cur.Revision)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return auth.ErrRevisionConflict
		}

		if req.ContentMd != nil || req.HasTags {
			allTags := mergeTags(parsed.Tags, req.Tags)
			if e := syncNoteTagsTx(ctx, conn, ownerID, noteID, allTags, nowMs); e != nil {
				return e
			}
		}
		if req.HasAttachments {
			if e := syncNoteAttachmentsTx(ctx, conn, ownerID, noteID, req.AttachmentIDs, nowMs); e != nil {
				return e
			}
		}
		if req.HasLinkedNotes {
			links := make([]LinkInput, 0, len(req.LinkedNoteIDs))
			for _, tid := range req.LinkedNoteIDs {
				links = append(links, LinkInput{TargetNoteID: tid, LinkType: "REFERENCE"})
			}
			if e := syncNoteLinksTx(ctx, conn, ownerID, noteID, links, nowMs); e != nil {
				return e
			}
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note", noteID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note", noteID, "UPSERT", newRev, nowMs)
	}
	return s.GetNote(ctx, ownerID, noteID)
}

func (s *Service) DeleteNote(ctx context.Context, ownerID, noteID string, expectedRev int64, permanent bool) error {
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64
	styles, _ := s.loadActiveTagStyles(ctx, ownerID)

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		if expectedRev > 0 && expectedRev != cur.Revision {
			_ = s.hydrateNoteSummaryTx(ctx, conn, cur, styles)
			return &auth.RevisionConflictError{
				EntityType:      "note",
				EntityID:        noteID,
				ExpectedRev:     expectedRev,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}
		newRev = cur.Revision + 1
		if permanent {
			if _, e := conn.ExecContext(ctx, `DELETE FROM notes WHERE id = ? AND owner_id = ?`, noteID, ownerID); e != nil {
				return e
			}
		} else {
			if _, e := conn.ExecContext(ctx, `
				UPDATE notes SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ? AND owner_id = ?
			`, nowMs, newRev, nowMs, noteID, ownerID); e != nil {
				return e
			}
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note", noteID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note", noteID, "DELETE", newRev, nowMs)
	}
	return nil
}

func (s *Service) RestoreNote(ctx context.Context, ownerID, noteID string) (*NoteDTO, error) {
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		newRev = cur.Revision + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE notes SET deleted_at_ms = NULL, revision = ?, updated_at_ms = ? WHERE id = ? AND owner_id = ?
		`, newRev, nowMs, noteID, ownerID); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note", noteID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note", noteID, "UPSERT", newRev, nowMs)
	}
	return s.GetNote(ctx, ownerID, noteID)
}

// --- Comments (strictly isolated from top-level notes list) ---

func (s *Service) ListComments(ctx context.Context, ownerID, noteID string, limit, offset int) ([]CommentDTO, bool, error) {
	if _, err := scanSingleNote(ctx, s.store.Reader(), ownerID, noteID); err != nil {
		return nil, false, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, note_id, author_id, parent_comment_id, content_md, revision, created_at_ms, updated_at_ms, deleted_at_ms
		FROM note_comments
		WHERE note_id = ? AND deleted_at_ms IS NULL
		ORDER BY created_at_ms ASC, id ASC
		LIMIT ? OFFSET ?
	`, noteID, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]CommentDTO, 0)
	hasMore := false
	for rows.Next() {
		var c CommentDTO
		var parentID sql.NullString
		var createdMs, updatedMs int64
		var deletedMs sql.NullInt64
		if err := rows.Scan(&c.ID, &c.NoteID, &c.AuthorID, &parentID, &c.ContentMd, &c.Revision, &createdMs, &updatedMs, &deletedMs); err != nil {
			return nil, false, err
		}
		if len(out) == limit {
			hasMore = true
			break
		}
		if parentID.Valid {
			v := parentID.String
			c.ParentCommentID = &v
		}
		c.AttachmentIDs = []string{}
		c.CreatedAt = time.UnixMilli(createdMs).UTC()
		c.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		if deletedMs.Valid {
			t := time.UnixMilli(deletedMs.Int64).UTC()
			c.DeletedAt = &t
		}
		out = append(out, c)
	}
	return out, hasMore, rows.Err()
}

func (s *Service) CreateComment(ctx context.Context, ownerID, noteID, contentMd string, parentCommentID *string) (*CommentDTO, error) {
	contentMd = strings.TrimSpace(contentMd)
	if contentMd == "" {
		return nil, fmt.Errorf("%w: comment content cannot be empty", auth.ErrValidation)
	}
	if len(contentMd) > s.maxContentBytes(ctx) {
		return nil, ErrPayloadTooLarge
	}
	id := auth.NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		note, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		if note.DeletedAt != nil {
			return auth.ErrNotFound
		}
		var parentArg any
		if parentCommentID != nil && strings.TrimSpace(*parentCommentID) != "" {
			var pExists int
			if e := conn.QueryRowContext(ctx, `SELECT count(*) FROM note_comments WHERE id = ? AND note_id = ? AND deleted_at_ms IS NULL`, strings.TrimSpace(*parentCommentID), noteID).Scan(&pExists); e != nil {
				return e
			}
			if pExists == 0 {
				return fmt.Errorf("%w: parentCommentId not found", auth.ErrValidation)
			}
			parentArg = strings.TrimSpace(*parentCommentID)
		}
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO note_comments (id, note_id, author_id, parent_comment_id, content_md, revision, created_at_ms, updated_at_ms)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)
		`, id, noteID, ownerID, parentArg, contentMd, nowMs, nowMs); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_comment", id, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_comment", id, "UPSERT", 1, nowMs)
	}
	return &CommentDTO{
		ID:              id,
		NoteID:          noteID,
		AuthorID:        ownerID,
		ParentCommentID: parentCommentID,
		ContentMd:       contentMd,
		AttachmentIDs:   []string{},
		Revision:        1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

func (s *Service) UpdateComment(ctx context.Context, ownerID, noteID, commentID, contentMd string, expectedRev int64) (*CommentDTO, error) {
	contentMd = strings.TrimSpace(contentMd)
	if contentMd == "" {
		return nil, fmt.Errorf("%w: comment content cannot be empty", auth.ErrValidation)
	}
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var updated CommentDTO
	var seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var cur CommentDTO
		var parentID sql.NullString
		var createdMs, updatedMs int64
		var deletedMs sql.NullInt64
		e := conn.QueryRowContext(ctx, `
			SELECT c.id, c.note_id, c.author_id, c.parent_comment_id, c.content_md, c.revision, c.created_at_ms, c.updated_at_ms, c.deleted_at_ms
			FROM note_comments c
			JOIN notes n ON n.id = c.note_id
			WHERE c.id = ? AND c.note_id = ? AND n.owner_id = ? AND c.deleted_at_ms IS NULL
		`, commentID, noteID, ownerID).Scan(&cur.ID, &cur.NoteID, &cur.AuthorID, &parentID, &cur.ContentMd, &cur.Revision, &createdMs, &updatedMs, &deletedMs)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		if parentID.Valid {
			v := parentID.String
			cur.ParentCommentID = &v
		}
		cur.AttachmentIDs = []string{}
		cur.CreatedAt = time.UnixMilli(createdMs).UTC()
		cur.UpdatedAt = time.UnixMilli(updatedMs).UTC()

		if expectedRev > 0 && expectedRev != cur.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "note_comment",
				EntityID:        commentID,
				ExpectedRev:     expectedRev,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}

		newRev := cur.Revision + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE note_comments SET content_md = ?, revision = ?, updated_at_ms = ? WHERE id = ? AND revision = ?
		`, contentMd, newRev, nowMs, commentID, cur.Revision); e != nil {
			return e
		}
		cur.ContentMd = contentMd
		cur.Revision = newRev
		cur.UpdatedAt = now
		updated = cur
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_comment", commentID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_comment", commentID, "UPSERT", updated.Revision, nowMs)
	}
	return &updated, nil
}

func (s *Service) DeleteComment(ctx context.Context, ownerID, noteID, commentID string) error {
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var curRev int64
		e := conn.QueryRowContext(ctx, `
			SELECT c.revision FROM note_comments c
			JOIN notes n ON n.id = c.note_id
			WHERE c.id = ? AND c.note_id = ? AND n.owner_id = ? AND c.deleted_at_ms IS NULL
		`, commentID, noteID, ownerID).Scan(&curRev)
		if errors.Is(e, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if e != nil {
			return e
		}
		newRev = curRev + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE note_comments SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ?
		`, nowMs, newRev, nowMs, commentID); e != nil {
			return e
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note_comment", commentID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note_comment", commentID, "DELETE", newRev, nowMs)
	}
	return nil
}

// --- Bidirectional Links & Reactions ---

func (s *Service) GetNoteLinks(ctx context.Context, ownerID, noteID string) (links []NoteLinkItemDTO, backlinks []NoteLinkItemDTO, err error) {
	if _, err := scanSingleNote(ctx, s.store.Reader(), ownerID, noteID); err != nil {
		return nil, nil, err
	}
	links = make([]NoteLinkItemDTO, 0)
	backlinks = make([]NoteLinkItemDTO, 0)

	fwdRows, err := s.store.Reader().QueryContext(ctx, `
		SELECT l.source_note_id, l.target_note_id, l.link_type, n.title, n.archived, n.deleted_at_ms
		FROM note_links l
		JOIN notes n ON n.id = l.target_note_id
		WHERE l.source_note_id = ? AND n.owner_id = ?
		ORDER BY l.created_at_ms ASC
	`, noteID, ownerID)
	if err != nil {
		return nil, nil, err
	}
	defer fwdRows.Close()
	for fwdRows.Next() {
		var item NoteLinkItemDTO
		var archived int
		var deletedMs sql.NullInt64
		if err := fwdRows.Scan(&item.SourceNoteID, &item.TargetNoteID, &item.LinkType, &item.TargetTitle, &archived, &deletedMs); err != nil {
			return nil, nil, err
		}
		item.TargetStatus = noteStatus(archived, deletedMs)
		links = append(links, item)
	}
	if err := fwdRows.Err(); err != nil {
		return nil, nil, err
	}

	backRows, err := s.store.Reader().QueryContext(ctx, `
		SELECT l.source_note_id, l.target_note_id, l.link_type, n.title, n.archived, n.deleted_at_ms
		FROM note_links l
		JOIN notes n ON n.id = l.source_note_id
		WHERE l.target_note_id = ? AND n.owner_id = ?
		ORDER BY l.created_at_ms ASC
	`, noteID, ownerID)
	if err != nil {
		return nil, nil, err
	}
	defer backRows.Close()
	for backRows.Next() {
		var item NoteLinkItemDTO
		var archived int
		var deletedMs sql.NullInt64
		if err := backRows.Scan(&item.SourceNoteID, &item.TargetNoteID, &item.LinkType, &item.TargetTitle, &archived, &deletedMs); err != nil {
			return nil, nil, err
		}
		item.TargetStatus = noteStatus(archived, deletedMs)
		backlinks = append(backlinks, item)
	}
	return links, backlinks, backRows.Err()
}

func (s *Service) ReplaceNoteLinks(ctx context.Context, ownerID, noteID string, links []LinkInput) ([]NoteLinkItemDTO, []NoteLinkItemDTO, error) {
	nowMs := s.clock.Now().UnixMilli()
	var seq, rev int64
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanSingleNote(ctx, conn, ownerID, noteID)
		if err != nil {
			return err
		}
		if e := syncNoteLinksTx(ctx, conn, ownerID, noteID, links, nowMs); e != nil {
			return e
		}
		rev = cur.Revision + 1
		if _, e := conn.ExecContext(ctx, `UPDATE notes SET revision = ?, updated_at_ms = ? WHERE id = ?`, rev, nowMs, noteID); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "note", noteID, "UPSERT", rev, nowMs)
		return e
	})
	if err != nil {
		return nil, nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "note", noteID, "UPSERT", rev, nowMs)
	}
	return s.GetNoteLinks(ctx, ownerID, noteID)
}

func (s *Service) ToggleNoteReaction(ctx context.Context, ownerID, noteID, emoji string) (*ReactionDTO, error) {
	emoji = strings.TrimSpace(emoji)
	if emoji == "" || len(emoji) > 32 {
		return nil, fmt.Errorf("%w: invalid emoji", auth.ErrValidation)
	}
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	var dto ReactionDTO

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := scanSingleNote(ctx, conn, ownerID, noteID); err != nil {
			return err
		}
		var existingID string
		var createdMs int64
		var deletedMs sql.NullInt64
		e := conn.QueryRowContext(ctx, `
			SELECT id, created_at_ms, deleted_at_ms FROM note_reactions
			WHERE target_type = 'NOTE' AND target_id = ? AND user_id = ? AND emoji = ?
		`, noteID, ownerID, emoji).Scan(&existingID, &createdMs, &deletedMs)
		if e == nil {
			if deletedMs.Valid {
				if _, e2 := conn.ExecContext(ctx, `UPDATE note_reactions SET deleted_at_ms = NULL, created_at_ms = ? WHERE id = ?`, nowMs, existingID); e2 != nil {
					return e2
				}
				createdMs = nowMs
			}
			dto = ReactionDTO{ID: existingID, UserID: ownerID, Emoji: emoji, CreatedAt: time.UnixMilli(createdMs).UTC()}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		id := auth.NewUUIDv7()
		if _, e2 := conn.ExecContext(ctx, `
			INSERT INTO note_reactions (id, target_type, target_id, user_id, emoji, created_at_ms)
			VALUES (?, 'NOTE', ?, ?, ?, ?)
		`, id, noteID, ownerID, emoji, nowMs); e2 != nil {
			return e2
		}
		dto = ReactionDTO{ID: id, UserID: ownerID, Emoji: emoji, CreatedAt: now}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

func (s *Service) DeleteNoteReaction(ctx context.Context, ownerID, noteID, reactionID string) error {
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, e := conn.ExecContext(ctx, `
			UPDATE note_reactions SET deleted_at_ms = ?
			WHERE id = ? AND target_type = 'NOTE' AND target_id = ? AND user_id = ? AND deleted_at_ms IS NULL
		`, nowMs, reactionID, noteID, ownerID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return auth.ErrNotFound
		}
		return nil
	})
}

// --- Internal helpers ---

type rowScanner interface {
	Scan(dest ...any) error
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func scanNoteRow(sc rowScanner) (NoteDTO, error) {
	var item NoteDTO
	var legacyUID sql.NullString
	var vis string
	var pinned, archived, hasTasks, hasIncomplete, hasCode, hasLinks int
	var locRaw sql.NullString
	var createdMs, updatedMs int64
	var deletedMs sql.NullInt64

	err := sc.Scan(
		&item.ID, &legacyUID, &item.OwnerID, &item.Title, &item.ContentMd, &vis,
		&pinned, &archived, &hasTasks, &hasIncomplete, &hasCode, &hasLinks,
		&locRaw, &item.Revision, &createdMs, &updatedMs, &deletedMs, &item.CommentCount,
	)
	if err != nil {
		return NoteDTO{}, err
	}
	if legacyUID.Valid {
		v := legacyUID.String
		item.LegacyUID = &v
	}
	item.Visibility = strings.ToLower(vis)
	item.IsPinned = pinned == 1
	item.Status = noteStatus(archived, deletedMs)
	item.Properties = NoteProperties{
		HasTaskList:        hasTasks == 1,
		HasIncompleteTasks: hasIncomplete == 1,
		HasCode:            hasCode == 1,
		HasLink:            hasLinks == 1,
	}
	if locRaw.Valid && strings.TrimSpace(locRaw.String) != "" {
		var loc NoteLocation
		if json.Unmarshal([]byte(locRaw.String), &loc) == nil {
			item.Location = &loc
		}
	}
	item.CreatedAt = time.UnixMilli(createdMs).UTC()
	item.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	if deletedMs.Valid {
		t := time.UnixMilli(deletedMs.Int64).UTC()
		item.DeletedAt = &t
	}
	item.Tags = []string{}
	item.AttachmentIDs = []string{}
	item.LinkedMindmapIDs = []string{}
	return item, nil
}

func scanSingleNote(ctx context.Context, q queryRower, ownerID, noteID string) (*NoteDTO, error) {
	row := q.QueryRowContext(ctx, `
		SELECT n.id, n.legacy_uid, n.owner_id, n.title, n.content_md, n.visibility,
		       n.pinned, n.archived, n.has_tasks, n.has_incomplete_tasks, n.has_code, n.has_links,
		       n.location_json, n.revision, n.created_at_ms, n.updated_at_ms, n.deleted_at_ms,
		       (SELECT count(*) FROM note_comments c WHERE c.note_id = n.id AND c.deleted_at_ms IS NULL) AS comment_cnt
		FROM notes n
		WHERE n.id = ? AND n.owner_id = ?
	`, noteID, ownerID)
	item, err := scanNoteRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Service) hydrateNoteSummary(ctx context.Context, item *NoteDTO, styles []compiledTagStyle) error {
	return hydrateNoteWithQuerier(ctx, s.store.Reader(), item, styles)
}

func (s *Service) hydrateNoteSummaryTx(ctx context.Context, conn *sql.Conn, item *NoteDTO, styles []compiledTagStyle) error {
	return hydrateNoteWithQuerier(ctx, conn, item, styles)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func hydrateNoteWithQuerier(ctx context.Context, q queryer, item *NoteDTO, styles []compiledTagStyle) error {
	// Tags
	tRows, err := q.QueryContext(ctx, `
		SELECT t.name FROM note_tags nt JOIN tags t ON t.id = nt.tag_id
		WHERE nt.note_id = ? ORDER BY t.name ASC
	`, item.ID)
	if err != nil {
		return err
	}
	tags := make([]string, 0)
	for tRows.Next() {
		var name string
		if e := tRows.Scan(&name); e == nil {
			tags = append(tags, name)
		}
	}
	_ = tRows.Close()
	item.Tags = tags

	// Apply tag styles (blur_content + bg_color).
	blur, bg := matchTagStyles(tags, styles)
	item.BlurContent = blur
	item.TagBgColor = bg

	// Direct attachments
	aRows, err := q.QueryContext(ctx, `
		SELECT attachment_id FROM note_attachments WHERE note_id = ? ORDER BY sort_order ASC, created_at_ms ASC
	`, item.ID)
	if err != nil {
		return err
	}
	attIDs := make([]string, 0)
	for aRows.Next() {
		var aid string
		if e := aRows.Scan(&aid); e == nil {
			attIDs = append(attIDs, aid)
		}
	}
	_ = aRows.Close()
	item.AttachmentIDs = attIDs

	// Linked mindmaps
	mRows, err := q.QueryContext(ctx, `
		SELECT DISTINCT mindmap_id FROM mindmap_note_links WHERE note_id = ?
	`, item.ID)
	if err != nil {
		return err
	}
	mmIDs := make([]string, 0)
	for mRows.Next() {
		var mid string
		if e := mRows.Scan(&mid); e == nil {
			mmIDs = append(mmIDs, mid)
		}
	}
	_ = mRows.Close()
	item.LinkedMindmapIDs = mmIDs
	return nil
}

func (s *Service) listDirectNoteAttachments(ctx context.Context, noteID string) ([]AttachmentSummaryDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT a.id, a.legacy_uid, a.filename, a.mime_type, a.plain_size_bytes, a.encryption_state, a.blob_status
		FROM note_attachments na
		JOIN attachments a ON a.id = na.attachment_id
		WHERE na.note_id = ? AND a.deleted_at_ms IS NULL
		ORDER BY na.sort_order ASC, na.created_at_ms ASC
	`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AttachmentSummaryDTO, 0)
	for rows.Next() {
		var a AttachmentSummaryDTO
		var legacy sql.NullString
		if err := rows.Scan(&a.ID, &legacy, &a.Filename, &a.MimeType, &a.PlainSizeBytes, &a.EncryptionState, &a.BlobStatus); err != nil {
			return nil, err
		}
		if legacy.Valid {
			v := legacy.String
			a.LegacyUID = &v
		}
		a.ContentURL = "/api/v1/attachments/" + a.ID + "/content"
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) listLinkedMindmapsForNote(ctx context.Context, ownerID, noteID string) ([]LinkedMindmapSummaryDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT m.id, m.title, l.node_id
		FROM mindmap_note_links l
		JOIN mindmaps m ON m.id = l.mindmap_id
		WHERE l.note_id = ? AND m.owner_id = ? AND m.deleted_at_ms IS NULL
	`, noteID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LinkedMindmapSummaryDTO, 0)
	for rows.Next() {
		var item LinkedMindmapSummaryDTO
		if err := rows.Scan(&item.MindmapID, &item.Title, &item.NodeID); err != nil {
			return nil, err
		}
		item.NodeText = item.Title
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) listReactions(ctx context.Context, targetType, targetID string) ([]ReactionDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, user_id, emoji, created_at_ms FROM note_reactions
		WHERE target_type = ? AND target_id = ? AND deleted_at_ms IS NULL
		ORDER BY created_at_ms ASC
	`, targetType, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ReactionDTO, 0)
	for rows.Next() {
		var r ReactionDTO
		var createdMs int64
		if err := rows.Scan(&r.ID, &r.UserID, &r.Emoji, &createdMs); err != nil {
			return nil, err
		}
		r.CreatedAt = time.UnixMilli(createdMs).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func syncNoteTagsTx(ctx context.Context, conn *sql.Conn, ownerID, noteID string, tags []string, nowMs int64) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM note_tags WHERE note_id = ?`, noteID); err != nil {
		return err
	}
	for _, raw := range tags {
		name := strings.Trim(strings.TrimPrefix(strings.TrimSpace(raw), "#"), "/")
		if name == "" || len(name) > 128 {
			continue
		}
		var tagID string
		err := conn.QueryRowContext(ctx, `SELECT id FROM tags WHERE owner_id = ? AND name = ?`, ownerID, name).Scan(&tagID)
		if errors.Is(err, sql.ErrNoRows) {
			tagID = auth.NewUUIDv7()
			if _, e := conn.ExecContext(ctx, `INSERT INTO tags (id, owner_id, name, created_at_ms) VALUES (?, ?, ?, ?)`, tagID, ownerID, name, nowMs); e != nil {
				return e
			}
		} else if err != nil {
			return err
		}
		if _, e := conn.ExecContext(ctx, `INSERT OR IGNORE INTO note_tags (note_id, tag_id) VALUES (?, ?)`, noteID, tagID); e != nil {
			return e
		}
	}
	return nil
}

func syncNoteAttachmentsTx(ctx context.Context, conn *sql.Conn, ownerID, noteID string, attIDs []string, nowMs int64) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM note_attachments WHERE note_id = ?`, noteID); err != nil {
		return err
	}
	for i, aid := range attIDs {
		aid = strings.TrimSpace(aid)
		if aid == "" {
			continue
		}
		var exists int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM attachments WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL`, aid, ownerID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: attachment %q not found", auth.ErrValidation, aid)
		}
		if _, e := conn.ExecContext(ctx, `
			INSERT OR IGNORE INTO note_attachments (note_id, attachment_id, sort_order, created_at_ms) VALUES (?, ?, ?, ?)
		`, noteID, aid, i, nowMs); e != nil {
			return e
		}
	}
	return nil
}

func syncNoteLinksTx(ctx context.Context, conn *sql.Conn, ownerID, noteID string, links []LinkInput, nowMs int64) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ?`, noteID); err != nil {
		return err
	}
	for _, l := range links {
		tid := strings.TrimSpace(l.TargetNoteID)
		if tid == "" {
			continue
		}
		if tid == noteID {
			return fmt.Errorf("%w: note cannot link to itself", auth.ErrValidation)
		}
		lt := strings.ToUpper(strings.TrimSpace(l.LinkType))
		if lt == "" {
			lt = "REFERENCE"
		}
		if lt != "REFERENCE" && lt != "EMBED" {
			return fmt.Errorf("%w: invalid linkType %q", auth.ErrValidation, l.LinkType)
		}
		var exists int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE id = ? AND owner_id = ?`, tid, ownerID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: target note %q not found", auth.ErrValidation, tid)
		}
		if _, e := conn.ExecContext(ctx, `
			INSERT OR IGNORE INTO note_links (source_note_id, target_note_id, link_type, created_at_ms)
			VALUES (?, ?, ?, ?)
		`, noteID, tid, lt, nowMs); e != nil {
			return e
		}
	}
	return nil
}

func (s *Service) maxContentBytes(ctx context.Context) int {
	if s.authSvc != nil {
		if cfg, err := s.authSvc.GetAdminSettings(ctx); err == nil && cfg.DefaultContentLengthLimit > 0 {
			return cfg.DefaultContentLengthLimit
		}
	}
	return 65536
}

func (s *Service) loadInstanceLocation(ctx context.Context) *time.Location {
	tz := "UTC"
	if s.authSvc != nil {
		tz = s.authSvc.GetInstanceTimezone(ctx)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

type compiledTagStyle struct {
	Pattern     string
	IsRegex     bool
	RE          *regexp.Regexp
	BgColor     string
	BlurContent bool
}

func (s *Service) loadActiveTagStyles(ctx context.Context, ownerID string) ([]compiledTagStyle, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT pattern, is_regex, bg_color, blur_content FROM tag_styles
		WHERE owner_id = ? AND deleted_at_ms IS NULL
		ORDER BY created_at_ms ASC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]compiledTagStyle, 0)
	for rows.Next() {
		var pattern, bg string
		var isRe, blur int
		if err := rows.Scan(&pattern, &isRe, &bg, &blur); err != nil {
			return nil, err
		}
		st := compiledTagStyle{
			Pattern:     pattern,
			IsRegex:     isRe == 1,
			BgColor:     bg,
			BlurContent: blur == 1,
		}
		if st.IsRegex {
			if re, err := regexp.Compile(pattern); err == nil {
				st.RE = re
			} else {
				continue
			}
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func matchTagStyles(tags []string, styles []compiledTagStyle) (blur bool, bgColor *string) {
	for _, tag := range tags {
		for _, st := range styles {
			matched := false
			if st.IsRegex && st.RE != nil {
				matched = st.RE.MatchString(tag)
			} else {
				matched = tag == st.Pattern || strings.HasPrefix(tag, st.Pattern+"/")
			}
			if matched {
				if st.BlurContent {
					blur = true
				}
				if bgColor == nil && st.BgColor != "" {
					c := st.BgColor
					bgColor = &c
				}
			}
		}
	}
	return blur, bgColor
}

func normalizeVisibility(v, fallback string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(v))
	if s == "" && fallback != "" {
		return fallback, nil
	}
	switch s {
	case "PRIVATE", "PROTECTED", "PUBLIC":
		return s, nil
	default:
		return "", fmt.Errorf("%w: invalid visibility %q", auth.ErrValidation, v)
	}
}

func mergeTags(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, t := range list {
			t = strings.Trim(strings.TrimPrefix(strings.TrimSpace(t), "#"), "/")
			if t == "" {
				continue
			}
			if _, ok := seen[t]; !ok {
				seen[t] = struct{}{}
				out = append(out, t)
			}
		}
	}
	slices.Sort(out)
	return out
}

func noteStatus(archived int, deletedMs sql.NullInt64) string {
	if deletedMs.Valid {
		return "deleted"
	}
	if archived == 1 {
		return "archived"
	}
	return "active"
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
