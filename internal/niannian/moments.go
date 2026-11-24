package niannian

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/notes"
)

const momentColumns = `m.id, m.title, a.id, m.moment_date, m.status, m.diary_title,
	SUBSTR(TRIM(m.diary_content), 1, 160), m.revision, m.created_at_ms, m.updated_at_ms, n.id,
	(SELECT COUNT(*) FROM niannian_messages x WHERE x.owner_id = m.owner_id AND x.moment_id = m.id),
	COALESCE((SELECT SUBSTR(TRIM(x.content), 1, 160) FROM niannian_messages x
		WHERE x.owner_id = m.owner_id AND x.moment_id = m.id ORDER BY x.seq DESC LIMIT 1), '')`

const ownedMoments = ` FROM niannian_moments m
	LEFT JOIN attachments a ON a.id = m.attachment_id AND a.owner_id = m.owner_id AND a.deleted_at_ms IS NULL
	LEFT JOIN notes n ON n.id = m.saved_note_id AND n.owner_id = m.owner_id
	WHERE m.owner_id = ? AND m.deleted_at_ms IS NULL`

type momentCursor struct {
	View       string `json:"view"`
	DateFilter string `json:"filter"`
	Date       string `json:"date"`
	Timestamp  int64  `json:"time"`
	ID         string `json:"id"`
}

func (s *Service) ListMoments(ctx context.Context, userID, view, dateFilter string, limit int, cursor string) (*MomentList, error) {
	if view == "" {
		view = "recent"
	}
	if view != "recent" && view != "calendar" {
		return nil, fmt.Errorf("%w: invalid moment view", ErrValidation)
	}
	if dateFilter != "" && !validDate(dateFilter) {
		return nil, fmt.Errorf("%w: date must be YYYY-MM-DD", ErrValidation)
	}
	if limit == 0 {
		limit = 30
	}
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 100", ErrValidation)
	}
	query := `SELECT ` + momentColumns + ownedMoments
	args := []any{userID}
	if dateFilter != "" {
		query += ` AND m.moment_date = ?`
		args = append(args, dateFilter)
	}
	if cursor != "" {
		var after momentCursor
		if len(cursor) > 1024 {
			return nil, fmt.Errorf("%w: invalid moment cursor", ErrValidation)
		}
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(data, &after) != nil || after.ID == "" || !validDate(after.Date) ||
			after.View != view || after.DateFilter != dateFilter {
			return nil, fmt.Errorf("%w: invalid moment cursor", ErrValidation)
		}
		if view == "calendar" {
			query += ` AND (m.moment_date, m.created_at_ms, m.id) < (?, ?, ?)`
			args = append(args, after.Date, after.Timestamp, after.ID)
		} else {
			query += ` AND (m.updated_at_ms, m.id) < (?, ?)`
			args = append(args, after.Timestamp, after.ID)
		}
	}
	if view == "calendar" {
		query += ` ORDER BY m.moment_date DESC, m.created_at_ms DESC, m.id DESC LIMIT ?`
	} else {
		query += ` ORDER BY m.updated_at_ms DESC, m.id DESC LIMIT ?`
	}
	rows, err := s.store.Reader().QueryContext(ctx, query, append(args, limit+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := MomentList{Items: make([]MomentSummary, 0, limit)}
	for rows.Next() {
		if len(result.Items) == limit {
			last := result.Items[limit-1]
			stamp := last.UpdatedAt
			if view == "calendar" {
				stamp = last.CreatedAt
			}
			encoded, err := json.Marshal(momentCursor{view, dateFilter, last.MomentDate, stamp.UnixMilli(), last.ID})
			if err != nil {
				return nil, err
			}
			next := base64.RawURLEncoding.EncodeToString(encoded)
			result.NextCursor = &next
			break
		}
		var summary MomentSummary
		if err := scanMoment(rows, &summary); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, summary)
	}
	return &result, rows.Err()
}

func (s *Service) CreateMoment(ctx context.Context, userID string, req CreateMomentRequest) (*Moment, error) {
	if req.MomentDate == "" {
		req.MomentDate = s.clock().Format(time.DateOnly)
	}
	if !validDate(req.MomentDate) {
		return nil, fmt.Errorf("%w: moment date must be YYYY-MM-DD", ErrValidation)
	}
	id := auth.NewUUIDv7()
	title := strings.TrimSpace(req.Title)
	if err := validateMomentText(title, "", ""); err != nil {
		return nil, err
	}
	var greeting string
	if req.AttachmentID != nil {
		if err := requireAttachment(ctx, s.store.Reader(), userID, *req.AttachmentID); err != nil {
			return nil, err
		}
		if s.ai != nil && (req.TriggerPhotoGreeting == nil || *req.TriggerPhotoGreeting) {
			var err error
			greeting, err = s.photoGreeting(ctx, userID, *req.AttachmentID, title)
			if err != nil {
				return nil, err
			}
		}
	}
	var moment *Moment
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if req.AttachmentID != nil {
			if err := requireAttachment(ctx, conn, userID, *req.AttachmentID); err != nil {
				return err
			}
		}
		now := s.clock().UnixMilli()
		if _, err := conn.ExecContext(ctx, `INSERT INTO niannian_moments
			(id, owner_id, title, attachment_id, moment_date, created_at_ms, updated_at_ms) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, userID, title, req.AttachmentID, req.MomentDate, now, now); err != nil {
			return err
		}
		if greeting != "" {
			msg := newMessage(id, 1, "assistant", greeting, "photo_greeting", nil, now)
			if err := insertMessage(ctx, conn, userID, msg); err != nil {
				return err
			}
		}
		var err error
		moment, err = readMoment(ctx, conn, userID, id)
		return err
	})
	return moment, err
}

func (s *Service) GetMoment(ctx context.Context, userID, momentID string) (*Moment, error) {
	tx, err := s.store.Reader().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return readMoment(ctx, tx, userID, momentID)
}

func readMoment(ctx context.Context, q queryer, userID, momentID string) (*Moment, error) {
	var item Moment
	row := q.QueryRowContext(ctx, `SELECT `+momentColumns+`, m.diary_content, m.diary_revision`+ownedMoments+` AND m.id = ?`, userID, momentID)
	if err := scanMoment(row, &item.MomentSummary, &item.DiaryContent, &item.DiaryRevision); err != nil {
		return nil, notFound(err)
	}
	rows, err := q.QueryContext(ctx, `SELECT id, moment_id, seq, role, content, input_mode, client_message_id, created_at_ms
		FROM niannian_messages WHERE owner_id = ? AND moment_id = ? ORDER BY seq`, userID, momentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	item.Messages = make([]Message, 0, item.MessageCount)
	for rows.Next() {
		var msg Message
		var created int64
		if err := rows.Scan(&msg.ID, &msg.MomentID, &msg.Seq, &msg.Role, &msg.Content, &msg.InputMode, &msg.ClientMessageID, &created); err != nil {
			return nil, err
		}
		msg.CreatedAt = time.UnixMilli(created).UTC()
		item.Messages = append(item.Messages, msg)
	}
	return &item, rows.Err()
}

func scanMoment(row rowScanner, item *MomentSummary, extra ...any) error {
	var created, updated int64
	dest := []any{&item.ID, &item.Title, &item.AttachmentID, &item.MomentDate, &item.Status, &item.DiaryTitle,
		&item.DiaryExcerpt, &item.Revision, &created, &updated, &item.SavedNoteID, &item.MessageCount, &item.LastMessageExcerpt}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return err
	}
	if item.AttachmentID != nil {
		url := "/api/v1/attachments/" + *item.AttachmentID + "/content"
		item.AttachmentURL = &url
	}
	item.CreatedAt, item.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return nil
}

func (s *Service) UpdateMoment(ctx context.Context, userID, momentID string, req UpdateMomentRequest) (*Moment, error) {
	var moment *Moment
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		current, err := readMoment(ctx, conn, userID, momentID)
		if err != nil {
			return err
		}
		if req.ExpectedRevision != current.Revision {
			return revisionConflict(current, req.ExpectedRevision)
		}
		title, date := current.Title, current.MomentDate
		diaryTitle, diaryContent := current.DiaryTitle, current.DiaryContent
		applyPatch(&title, req.Title)
		applyPatch(&date, req.MomentDate)
		applyPatch(&diaryTitle, req.DiaryTitle)
		applyPatch(&diaryContent, req.DiaryContent)
		if !validDate(date) {
			return fmt.Errorf("%w: moment date must be YYYY-MM-DD", ErrValidation)
		}
		title, diaryTitle = strings.TrimSpace(title), strings.TrimSpace(diaryTitle)
		if err := validateMomentText(title, diaryTitle, diaryContent); err != nil {
			return err
		}
		status, diaryRevision := current.Status, current.DiaryRevision
		if diaryTitle != current.DiaryTitle || diaryContent != current.DiaryContent {
			diaryRevision++
			status = diaryStatus(status, diaryContent)
		}
		if _, err := conn.ExecContext(ctx, `UPDATE niannian_moments SET title = ?, moment_date = ?, diary_title = ?,
			diary_content = ?, status = ?, diary_revision = ?, revision = revision + 1, updated_at_ms = MAX(updated_at_ms, ?)
			WHERE owner_id = ? AND id = ? AND deleted_at_ms IS NULL`, title, date, diaryTitle, diaryContent, status,
			diaryRevision, s.clock().UnixMilli(), userID, momentID); err != nil {
			return err
		}
		moment, err = readMoment(ctx, conn, userID, momentID)
		return err
	})
	return moment, err
}

func (s *Service) DeleteMoment(ctx context.Context, userID, momentID string) error {
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		now := s.clock().UnixMilli()
		return requireChanged(conn.ExecContext(ctx, `UPDATE niannian_moments SET deleted_at_ms = ?, updated_at_ms = MAX(updated_at_ms, ?),
			revision = revision + 1 WHERE owner_id = ? AND id = ? AND deleted_at_ms IS NULL`, now, now, userID, momentID))
	})
}

func (s *Service) DeleteMomentPermanent(ctx context.Context, userID, momentID string) error {
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		return requireChanged(conn.ExecContext(ctx, `DELETE FROM niannian_moments WHERE owner_id = ? AND id = ?`, userID, momentID))
	})
}

func requireAttachment(ctx context.Context, q queryer, userID, attachmentID string) error {
	var present int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM attachments WHERE owner_id = ? AND id = ? AND deleted_at_ms IS NULL`,
		userID, attachmentID).Scan(&present)
	return notFound(err)
}

func validDate(date string) bool {
	_, err := time.Parse(time.DateOnly, date)
	return err == nil && len(date) == len(time.DateOnly)
}

func validateMomentText(title, diaryTitle, diaryContent string) error {
	if utf8.RuneCountInString(title) > 200 || utf8.RuneCountInString(diaryTitle) > 200 {
		return fmt.Errorf("%w: title exceeds 200 characters", ErrValidation)
	}
	if len(diaryContent) > notes.MaxNoteContentBytes {
		return notes.ErrPayloadTooLarge
	}
	return nil
}

func diaryStatus(status, content string) string {
	if status == "saved" {
		return status
	}
	if strings.TrimSpace(content) == "" {
		return "chatting"
	}
	return "diary_ready"
}

func revisionConflict(moment *Moment, expected int64) error {
	return &auth.RevisionConflictError{EntityType: "niannian_moment", EntityID: moment.ID,
		ExpectedRev: expected, ServerRev: moment.Revision, ServerUpdatedAt: moment.UpdatedAt, ServerSnapshot: moment}
}
