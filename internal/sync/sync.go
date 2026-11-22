package sync

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/db"
)

var (
	ErrSyncCursorExpired   = errors.New("sync cursor is older than retained change log; full resync required")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request payload")
)

const (
	DefaultChangesLimit = 200
	MaxChangesLimit     = 500
	IdempotencyTTL      = 24 * time.Hour
)

// SyncHint is a lightweight wake-up event pushed over per-user SSE streams (SEC-11).
type SyncHint struct {
	Seq        int64  `json:"seq"`
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	Op         string `json:"op"`
	Revision   int64  `json:"revision"`
	OccurredAt string `json:"occurredAt"`
}

// ChangeItem represents a single entry returned by GET /api/v1/sync/changes.
type ChangeItem struct {
	Seq        int64          `json:"seq"`
	EntityType string         `json:"entityType"`
	EntityID   string         `json:"entityId"`
	Op         string         `json:"op"`
	Revision   int64          `json:"revision"`
	OccurredAt time.Time      `json:"occurredAt"`
	Payload    map[string]any `json:"payload"`
}

// ChangesResponse represents GET /api/v1/sync/changes data.
type ChangesResponse struct {
	Changes        []ChangeItem `json:"changes"`
	LatestSeq      int64        `json:"latestSeq"`
	MinRetainedSeq int64        `json:"minRetainedSeq"`
	HasMore        bool         `json:"hasMore"`
}

// IdempotencyRecord holds a cached mutation response.
type IdempotencyRecord struct {
	StatusCode   int
	ResponseJSON []byte
}

// AppendChangeTx appends a monotonic sync_change_log entry inside an active BEGIN IMMEDIATE transaction.
func AppendChangeTx(ctx context.Context, conn *sql.Conn, ownerID, entityType, entityID, op string, revision, occurredAtMs int64) (int64, error) {
	opUpper := strings.ToUpper(strings.TrimSpace(op))
	if opUpper != "UPSERT" && opUpper != "DELETE" {
		return 0, fmt.Errorf("invalid sync op %q", op)
	}
	res, err := conn.ExecContext(ctx, `
		INSERT INTO sync_change_log (owner_id, entity_type, entity_id, op, revision, occurred_at_ms)
		VALUES (?, ?, ?, ?, ?, ?)
	`, ownerID, entityType, entityID, opUpper, revision, occurredAtMs)
	if err != nil {
		return 0, fmt.Errorf("append sync_change_log: %w", err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// Hub fans out lightweight sync_hint notifications strictly isolated by ownerID (SEC-11).
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[chan SyncHint]struct{}
}

func NewHub() *Hub {
	return &Hub{
		subs: make(map[string]map[chan SyncHint]struct{}),
	}
}

// Subscribe registers a buffered channel scoped strictly to userID.
func (h *Hub) Subscribe(userID string) (<-chan SyncHint, func()) {
	ch := make(chan SyncHint, 64)
	h.mu.Lock()
	if h.subs[userID] == nil {
		h.subs[userID] = make(map[chan SyncHint]struct{})
	}
	h.subs[userID][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			if set, ok := h.subs[userID]; ok {
				delete(set, ch)
				if len(set) == 0 {
					delete(h.subs, userID)
				}
			}
			h.mu.Unlock()
			close(ch)
		})
	}
	return ch, cancel
}

// Publish delivers a sync_hint ONLY to subscribers of ownerID (non-blocking).
func (h *Hub) Publish(ownerID string, hint SyncHint) {
	if h == nil || ownerID == "" {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs[ownerID] {
		select {
		case ch <- hint:
		default:
			// Drop hint if slow consumer is backed up; client will catch up via /sync/changes.
		}
	}
}

// Service manages incremental sync queries, retention pruning, idempotency, and SSE hub notifications.
type Service struct {
	store *db.Store
	hub   *Hub
	clock auth.Clock
}

func NewService(store *db.Store, hub *Hub, clock auth.Clock) *Service {
	if hub == nil {
		hub = NewHub()
	}
	if clock == nil {
		clock = auth.RealClock{}
	}
	return &Service{
		store: store,
		hub:   hub,
		clock: clock,
	}
}

func (s *Service) Hub() *Hub {
	return s.hub
}

// Notify publishes a sync_hint for ownerID after transaction commit.
func (s *Service) Notify(ownerID string, seq int64, entityType, entityID, op string, revision, occurredAtMs int64) {
	if seq <= 0 || s.hub == nil {
		return
	}
	s.hub.Publish(ownerID, SyncHint{
		Seq:        seq,
		EntityType: entityType,
		EntityID:   entityID,
		Op:         strings.ToLower(op),
		Revision:   revision,
		OccurredAt: time.UnixMilli(occurredAtMs).UTC().Format(time.RFC3339Nano),
	})
}

// GetChanges pulls incremental changes for ownerID strictly after sinceSeq.
// Returns ErrSyncCursorExpired (HTTP 410) when sinceSeq predates the retained floor.
func (s *Service) GetChanges(ctx context.Context, ownerID string, sinceSeq int64, limit int) (*ChangesResponse, error) {
	if sinceSeq < 0 {
		sinceSeq = 0
	}
	if limit <= 0 {
		limit = DefaultChangesLimit
	}
	if limit > MaxChangesLimit {
		limit = MaxChangesLimit
	}

	var latestSeq int64
	_ = s.store.Reader().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM sync_change_log WHERE owner_id = ?`, ownerID,
	).Scan(&latestSeq)

	minRetainedSeq, err := s.getMinRetainedSeq(ctx, ownerID)
	if err != nil {
		return nil, err
	}

	// If history was pruned up to minRetainedSeq and client holds a non-zero cursor strictly below
	// minRetainedSeq-1, intermediate changes/tombstones were lost -> force 410 SYNC_CURSOR_EXPIRED.
	if sinceSeq > 0 && minRetainedSeq > 1 && sinceSeq < minRetainedSeq-1 {
		return nil, ErrSyncCursorExpired
	}

	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT seq, entity_type, entity_id, op, revision, occurred_at_ms
		FROM sync_change_log
		WHERE owner_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`, ownerID, sinceSeq, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ChangeItem, 0, min(limit, 64))
	hasMore := false
	for rows.Next() {
		var c ChangeItem
		var opStr string
		var occurredMs int64
		if err := rows.Scan(&c.Seq, &c.EntityType, &c.EntityID, &opStr, &c.Revision, &occurredMs); err != nil {
			return nil, err
		}
		if len(items) == limit {
			hasMore = true
			break
		}
		c.Op = strings.ToLower(opStr)
		c.OccurredAt = time.UnixMilli(occurredMs).UTC()
		items = append(items, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &ChangesResponse{
		Changes:        items,
		LatestSeq:      latestSeq,
		MinRetainedSeq: minRetainedSeq,
		HasMore:        hasMore,
	}, nil
}

// PruneBefore deletes sync_change_log rows for ownerID with seq < keepFromSeq and records the retention floor.
// Used by maintenance jobs and TC-SYNC-05 tests to verify 410 SYNC_CURSOR_EXPIRED.
func (s *Service) PruneBefore(ctx context.Context, ownerID string, keepFromSeq int64) error {
	if keepFromSeq <= 1 {
		return nil
	}
	nowMs := s.clock.Now().UnixMilli()
	key := retentionSettingKey(ownerID)
	valJSON, _ := json.Marshal(map[string]int64{"min_retained_seq": keepFromSeq})

	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx,
			`DELETE FROM sync_change_log WHERE owner_id = ? AND seq < ?`,
			ownerID, keepFromSeq,
		); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `
			INSERT INTO instance_settings (key, value_json, updated_by, updated_at_ms)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at_ms = excluded.updated_at_ms
		`, key, string(valJSON), ownerID, nowMs)
		return err
	})
}

func (s *Service) getMinRetainedSeq(ctx context.Context, ownerID string) (int64, error) {
	var minFromTable int64
	_ = s.store.Reader().QueryRowContext(ctx,
		`SELECT COALESCE(MIN(seq), 0) FROM sync_change_log WHERE owner_id = ?`, ownerID,
	).Scan(&minFromTable)

	var raw string
	err := s.store.Reader().QueryRowContext(ctx,
		`SELECT value_json FROM instance_settings WHERE key = ?`, retentionSettingKey(ownerID),
	).Scan(&raw)
	if err == nil && raw != "" {
		var cfg struct {
			MinRetainedSeq int64 `json:"min_retained_seq"`
		}
		if json.Unmarshal([]byte(raw), &cfg) == nil && cfg.MinRetainedSeq > minFromTable {
			return cfg.MinRetainedSeq, nil
		}
	}
	return minFromTable, nil
}

func retentionSettingKey(ownerID string) string {
	return "sync_retention:" + ownerID
}

// HashRequestBody computes a stable SHA-256 hex digest for idempotency conflict detection.
func HashRequestBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// LookupIdempotency returns a cached response if (ownerID, key, methodPath) exists and matches requestHash.
func (s *Service) LookupIdempotency(ctx context.Context, ownerID, key, methodPath, requestHash string) (*IdempotencyRecord, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, nil
	}
	nowMs := s.clock.Now().UnixMilli()
	var storedHash, respJSON string
	var statusCode int
	var expiresMs int64
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT request_hash, status_code, response_json, expires_at_ms
		FROM idempotency_records
		WHERE owner_id = ? AND idempotency_key = ? AND method_path = ?
	`, ownerID, key, methodPath).Scan(&storedHash, &statusCode, &respJSON, &expiresMs)
	if errors.Is(err, sql.ErrNoRows) || expiresMs <= nowMs {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if storedHash != requestHash {
		return nil, ErrIdempotencyConflict
	}
	return &IdempotencyRecord{
		StatusCode:   statusCode,
		ResponseJSON: []byte(respJSON),
	}, nil
}

// SaveIdempotency persists a completed mutation response for replay deduplication.
func (s *Service) SaveIdempotency(ctx context.Context, ownerID, key, methodPath, requestHash string, statusCode int, responseJSON []byte) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	expMs := now.Add(IdempotencyTTL).UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `
			INSERT INTO idempotency_records (owner_id, idempotency_key, method_path, request_hash, status_code, response_json, created_at_ms, expires_at_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(owner_id, idempotency_key, method_path) DO UPDATE SET
				request_hash = excluded.request_hash,
				status_code = excluded.status_code,
				response_json = excluded.response_json,
				created_at_ms = excluded.created_at_ms,
				expires_at_ms = excluded.expires_at_ms
		`, ownerID, key, methodPath, requestHash, statusCode, string(responseJSON), nowMs, expMs)
		return err
	})
}
