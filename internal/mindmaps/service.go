package mindmaps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

// MindmapSummary represents list items for GET /api/v1/mindmaps.
type MindmapSummary struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	SchemaVersion   int        `json:"schemaVersion"`
	Layout          string     `json:"layout"`
	NodeCount       int        `json:"nodeCount"`
	LinkedNoteCount int        `json:"linkedNoteCount"`
	Status          string     `json:"status"`
	IsPinned        bool       `json:"isPinned"`
	Revision        int64      `json:"revision"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	DeletedAt       *time.Time `json:"deletedAt"`
}

// MindmapDocument represents the full MindmapDocumentV1 payload.
type MindmapDocument struct {
	MindmapSummary
	Tree *NodeV1 `json:"tree"`
}

// LinkedNoteItem represents GET /api/v1/mindmaps/{mindmapId}/links items.
type LinkedNoteItem struct {
	NodeID    string     `json:"nodeId"`
	NoteID    string     `json:"noteId"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

// CreateRequest represents POST /api/v1/mindmaps.
type CreateRequest struct {
	Title            string  `json:"title"`
	Layout           string  `json:"layout"`
	Tree             *NodeV1 `json:"tree"`
	IsPinned         bool    `json:"isPinned"`
	ClientMutationID string  `json:"clientMutationId"`
}

// UpdateRequest represents PATCH /api/v1/mindmaps/{mindmapId}.
type UpdateRequest struct {
	ExpectedRevision int64   `json:"expectedRevision"`
	Title            *string `json:"title"`
	Layout           *string `json:"layout"`
	Tree             *NodeV1 `json:"tree"`
	Status           *string `json:"status"`
	IsPinned         *bool   `json:"isPinned"`
	ClientMutationID string  `json:"clientMutationId"`
}

// Service manages standalone hierarchical mindmaps.
type Service struct {
	store   *db.Store
	syncSvc *msync.Service
	clock   auth.Clock
}

func NewService(store *db.Store, syncSvc *msync.Service, clock auth.Clock) *Service {
	if clock == nil {
		clock = auth.RealClock{}
	}
	return &Service{
		store:   store,
		syncSvc: syncSvc,
		clock:   clock,
	}
}

func (s *Service) Create(ctx context.Context, ownerID string, req CreateRequest) (*MindmapDocument, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "未命名思维导图"
	}
	if len([]rune(title)) > 200 {
		return nil, fmt.Errorf("%w: title exceeds 200 characters", auth.ErrValidation)
	}
	layout, err := ValidateLayout(req.Layout)
	if err != nil {
		return nil, err
	}
	vt, err := ValidateTree(req.Tree)
	if err != nil {
		return nil, err
	}

	id := auth.NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	pinned := boolToInt(req.IsPinned)
	var seq int64

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO mindmaps (id, owner_id, title, schema_version, layout_mode, tree_json, node_count, search_text, archived, pinned, revision, created_at_ms, updated_at_ms)
			VALUES (?, ?, ?, 1, ?, ?, ?, ?, 0, ?, 1, ?, ?)
		`, id, ownerID, title, layout, vt.TreeJSON, vt.NodeCount, vt.SearchText, pinned, nowMs, nowMs); e != nil {
			return e
		}
		if e := syncMindmapLinksTx(ctx, conn, ownerID, id, vt.NoteLinks, nowMs); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "mindmap", id, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "mindmap", id, "UPSERT", 1, nowMs)
	}
	return s.Get(ctx, ownerID, id)
}

func (s *Service) List(ctx context.Context, ownerID, status, query string, limit, offset int) ([]MindmapSummary, bool, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	where := []string{"m.owner_id = ?"}
	args := []any{ownerID}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "active":
		where = append(where, "m.deleted_at_ms IS NULL AND m.archived = 0")
	case "archived":
		where = append(where, "m.deleted_at_ms IS NULL AND m.archived = 1")
	case "deleted":
		where = append(where, "m.deleted_at_ms IS NOT NULL")
	default:
		return nil, false, fmt.Errorf("%w: invalid status %q", auth.ErrValidation, status)
	}

	if q := strings.TrimSpace(query); q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, "(m.title LIKE ? ESCAPE '\\' OR m.search_text LIKE ? ESCAPE '\\')")
		args = append(args, like, like)
	}

	args = append(args, limit+1, offset)
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT m.id, m.title, m.schema_version, m.layout_mode, m.node_count,
		       (SELECT count(*) FROM mindmap_note_links l WHERE l.mindmap_id = m.id) AS linked_cnt,
		       m.archived, m.pinned, m.revision, m.created_at_ms, m.updated_at_ms, m.deleted_at_ms
		FROM mindmaps m
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY m.pinned DESC, m.updated_at_ms DESC, m.id DESC
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]MindmapSummary, 0)
	hasMore := false
	for rows.Next() {
		var item MindmapSummary
		var archived, pinned int
		var createdMs, updatedMs int64
		var deletedMs sql.NullInt64
		if err := rows.Scan(
			&item.ID, &item.Title, &item.SchemaVersion, &item.Layout, &item.NodeCount, &item.LinkedNoteCount,
			&archived, &pinned, &item.Revision, &createdMs, &updatedMs, &deletedMs,
		); err != nil {
			return nil, false, err
		}
		if len(out) == limit {
			hasMore = true
			break
		}
		item.Status = computeStatus(archived, deletedMs)
		item.IsPinned = pinned == 1
		item.CreatedAt = time.UnixMilli(createdMs).UTC()
		item.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		if deletedMs.Valid {
			t := time.UnixMilli(deletedMs.Int64).UTC()
			item.DeletedAt = &t
		}
		out = append(out, item)
	}
	return out, hasMore, rows.Err()
}

func (s *Service) Get(ctx context.Context, ownerID, mindmapID string) (*MindmapDocument, error) {
	return scanMindmapDoc(ctx, s.store.Reader(), ownerID, mindmapID)
}

func (s *Service) Update(ctx context.Context, ownerID, mindmapID string, req UpdateRequest) (*MindmapDocument, error) {
	var nextLayout *string
	if req.Layout != nil {
		l, err := ValidateLayout(*req.Layout)
		if err != nil {
			return nil, err
		}
		nextLayout = &l
	}
	var vt *ValidatedTree
	if req.Tree != nil {
		v, err := ValidateTree(req.Tree)
		if err != nil {
			return nil, err
		}
		vt = v
	}
	if req.Title != nil && len([]rune(strings.TrimSpace(*req.Title))) > 200 {
		return nil, fmt.Errorf("%w: title exceeds 200 characters", auth.ErrValidation)
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if st != "active" && st != "archived" {
			return nil, fmt.Errorf("%w: status must be active or archived", auth.ErrValidation)
		}
	}

	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanMindmapDoc(ctx, conn, ownerID, mindmapID)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return auth.ErrNotFound
		}
		if req.ExpectedRevision > 0 && req.ExpectedRevision != cur.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "mindmap",
				EntityID:        mindmapID,
				ExpectedRev:     req.ExpectedRevision,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}

		title := cur.Title
		if req.Title != nil {
			t := strings.TrimSpace(*req.Title)
			if t != "" {
				title = t
			}
		}
		layout := cur.Layout
		if nextLayout != nil {
			layout = *nextLayout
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
		pinned := boolToInt(cur.IsPinned)
		if req.IsPinned != nil {
			pinned = boolToInt(*req.IsPinned)
		}

		treeJSON, _ := json.Marshal(cur.Tree)
		treeStr := string(treeJSON)
		nodeCount := cur.NodeCount
		var searchText string
		_ = conn.QueryRowContext(ctx, `SELECT search_text FROM mindmaps WHERE id = ?`, mindmapID).Scan(&searchText)

		if vt != nil {
			treeStr = vt.TreeJSON
			nodeCount = vt.NodeCount
			searchText = vt.SearchText
		}

		newRev = cur.Revision + 1
		res, e := conn.ExecContext(ctx, `
			UPDATE mindmaps
			SET title = ?, layout_mode = ?, tree_json = ?, node_count = ?, search_text = ?, archived = ?, pinned = ?, revision = ?, updated_at_ms = ?
			WHERE id = ? AND owner_id = ? AND revision = ?
		`, title, layout, treeStr, nodeCount, searchText, archived, pinned, newRev, nowMs, mindmapID, ownerID, cur.Revision)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return auth.ErrRevisionConflict
		}
		if vt != nil {
			if e := syncMindmapLinksTx(ctx, conn, ownerID, mindmapID, vt.NoteLinks, nowMs); e != nil {
				return e
			}
		}
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "mindmap", mindmapID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "mindmap", mindmapID, "UPSERT", newRev, nowMs)
	}
	return s.Get(ctx, ownerID, mindmapID)
}

func (s *Service) Delete(ctx context.Context, ownerID, mindmapID string, expectedRev int64, permanent bool) error {
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanMindmapDoc(ctx, conn, ownerID, mindmapID)
		if err != nil {
			return err
		}
		if expectedRev > 0 && expectedRev != cur.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "mindmap",
				EntityID:        mindmapID,
				ExpectedRev:     expectedRev,
				ServerRev:       cur.Revision,
				ServerUpdatedAt: cur.UpdatedAt,
				ServerSnapshot:  cur,
			}
		}
		newRev = cur.Revision + 1
		if permanent {
			if _, e := conn.ExecContext(ctx, `DELETE FROM mindmaps WHERE id = ? AND owner_id = ?`, mindmapID, ownerID); e != nil {
				return e
			}
		} else {
			if _, e := conn.ExecContext(ctx, `
				UPDATE mindmaps SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ? AND owner_id = ?
			`, nowMs, newRev, nowMs, mindmapID, ownerID); e != nil {
				return e
			}
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "mindmap", mindmapID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "mindmap", mindmapID, "DELETE", newRev, nowMs)
	}
	return nil
}

func (s *Service) Restore(ctx context.Context, ownerID, mindmapID string) (*MindmapDocument, error) {
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		cur, err := scanMindmapDoc(ctx, conn, ownerID, mindmapID)
		if err != nil {
			return err
		}
		newRev = cur.Revision + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE mindmaps SET deleted_at_ms = NULL, revision = ?, updated_at_ms = ? WHERE id = ? AND owner_id = ?
		`, newRev, nowMs, mindmapID, ownerID); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "mindmap", mindmapID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "mindmap", mindmapID, "UPSERT", newRev, nowMs)
	}
	return s.Get(ctx, ownerID, mindmapID)
}

// GetLinks returns all notes referenced by nodes of mindmapID, gracefully reporting archived/deleted status.
func (s *Service) GetLinks(ctx context.Context, ownerID, mindmapID string) ([]LinkedNoteItem, error) {
	doc, err := s.Get(ctx, ownerID, mindmapID)
	if err != nil {
		return nil, err
	}
	// Walk authoritative tree_json to include even permanently-deleted note IDs with graceful status="deleted".
	var pairs []NodeLinkPair
	var walk func(n *NodeV1)
	walk = func(n *NodeV1) {
		if n == nil {
			return
		}
		for _, nid := range n.LinkedNoteIDs {
			pairs = append(pairs, NodeLinkPair{NodeID: n.NodeID, NoteID: nid})
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc.Tree)

	out := make([]LinkedNoteItem, 0, len(pairs))
	for _, p := range pairs {
		item := LinkedNoteItem{
			NodeID: p.NodeID,
			NoteID: p.NoteID,
			Title:  "",
			Status: "deleted",
		}
		var title string
		var archived int
		var updatedMs int64
		var deletedMs sql.NullInt64
		qErr := s.store.Reader().QueryRowContext(ctx, `
			SELECT title, archived, updated_at_ms, deleted_at_ms
			FROM notes WHERE id = ? AND owner_id = ?
		`, p.NoteID, ownerID).Scan(&title, &archived, &updatedMs, &deletedMs)
		if qErr == nil {
			item.Title = title
			item.Status = computeStatus(archived, deletedMs)
			t := time.UnixMilli(updatedMs).UTC()
			item.UpdatedAt = &t
		}
		out = append(out, item)
	}
	return out, nil
}

// Export renders a mindmap as JSON or Markdown outline.
func (s *Service) Export(ctx context.Context, ownerID, mindmapID, format string) (string, string, error) {
	doc, err := s.Get(ctx, ownerID, mindmapID)
	if err != nil {
		return "", "", err
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return "", "", err
		}
		return "json", string(b), nil
	case "markdown":
		return "markdown", RenderMarkdownOutline(doc.Title, doc.Tree), nil
	default:
		return "", "", fmt.Errorf("%w: unsupported export format %q", auth.ErrValidation, format)
	}
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func scanMindmapDoc(ctx context.Context, q queryRower, ownerID, mindmapID string) (*MindmapDocument, error) {
	var doc MindmapDocument
	var treeRaw string
	var archived, pinned int
	var createdMs, updatedMs int64
	var deletedMs sql.NullInt64
	err := q.QueryRowContext(ctx, `
		SELECT m.id, m.title, m.schema_version, m.layout_mode, m.tree_json, m.node_count,
		       (SELECT count(*) FROM mindmap_note_links l WHERE l.mindmap_id = m.id) AS linked_cnt,
		       m.archived, m.pinned, m.revision, m.created_at_ms, m.updated_at_ms, m.deleted_at_ms
		FROM mindmaps m
		WHERE m.id = ? AND m.owner_id = ?
	`, mindmapID, ownerID).Scan(
		&doc.ID, &doc.Title, &doc.SchemaVersion, &doc.Layout, &treeRaw, &doc.NodeCount, &doc.LinkedNoteCount,
		&archived, &pinned, &doc.Revision, &createdMs, &updatedMs, &deletedMs,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var root NodeV1
	if err := json.Unmarshal([]byte(treeRaw), &root); err != nil {
		return nil, fmt.Errorf("decode mindmap tree_json: %w", err)
	}
	doc.Tree = &root
	doc.Status = computeStatus(archived, deletedMs)
	doc.IsPinned = pinned == 1
	doc.CreatedAt = time.UnixMilli(createdMs).UTC()
	doc.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	if deletedMs.Valid {
		t := time.UnixMilli(deletedMs.Int64).UTC()
		doc.DeletedAt = &t
	}
	return &doc, nil
}

func syncMindmapLinksTx(ctx context.Context, conn *sql.Conn, ownerID, mindmapID string, links []NodeLinkPair, nowMs int64) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM mindmap_note_links WHERE mindmap_id = ?`, mindmapID); err != nil {
		return err
	}
	for _, pair := range links {
		// Only insert FK row if target note exists and belongs to ownerID.
		// tree_json still preserves linkedNoteIds for graceful degradation if deleted later.
		var exists int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE id = ? AND owner_id = ?`, pair.NoteID, ownerID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		}
		if _, err := conn.ExecContext(ctx, `
			INSERT OR IGNORE INTO mindmap_note_links (mindmap_id, node_id, note_id, created_at_ms)
			VALUES (?, ?, ?, ?)
		`, mindmapID, pair.NodeID, pair.NoteID, nowMs); err != nil {
			return err
		}
	}
	return nil
}

func computeStatus(archived int, deletedMs sql.NullInt64) string {
	if deletedMs.Valid {
		return "deleted"
	}
	if archived == 1 {
		return "archived"
	}
	return "active"
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
