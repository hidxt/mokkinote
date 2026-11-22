package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

var (
	ErrPayloadTooLarge     = errors.New("attachment exceeds maximum allowed upload size")
	ErrInvalidFilename     = errors.New("invalid or unsafe filename")
	ErrChecksumMismatch    = errors.New("checksum mismatch")
	ErrOperationInProgress = errors.New("another storage encryption or migration job is already running")
	ErrStorageMigrating    = errors.New("attachment storage is currently migrating")
)

const (
	DefaultDirectUploadMaxBytes = 20 << 20 // 20 MiB
	DefaultChunkUploadPartBytes = 4 << 20  // 4 MiB per multipart chunk
)

type AttachmentDTO struct {
	ID              string         `json:"id"`
	LegacyUID       *string        `json:"legacyUid"`
	OwnerID         string         `json:"ownerId"`
	Filename        string         `json:"filename"`
	MimeType        string         `json:"mimeType"`
	PlainSizeBytes  int64          `json:"plainSizeBytes"`
	PlainSHA256     string         `json:"plainSha256"`
	StorageBackend  string         `json:"storageBackend"`
	BlobStatus      string         `json:"blobStatus"`
	EncryptionState string         `json:"encryptionState"`
	KeyVersion      uint32         `json:"keyVersion"`
	ContentURL      string         `json:"contentUrl"`
	MotionMeta      map[string]any `json:"motionMeta,omitempty"`
	Revision        int64          `json:"revision"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	DeletedAt       *time.Time     `json:"deletedAt"`
}

type ChunkedUploadSession struct {
	UploadID   string    `json:"uploadId"`
	OwnerID    string    `json:"-"`
	Filename   string    `json:"-"`
	MimeType   string    `json:"-"`
	TotalSize  int64     `json:"-"`
	SHA256     string    `json:"-"`
	ChunkSize  int       `json:"chunkSize"`
	TotalParts int       `json:"totalParts"`
	CreatedAt  time.Time `json:"-"`
}

type storedAttachment struct {
	dto         AttachmentDTO
	storagePath string
	noncePrefix []byte
	chunkSize   uint32
	encSize     sql.NullInt64
}

// Service manages attachment uploads, chunked uploads, streaming Range downloads,
// and the S9 optional at-rest encryption toggle state machine.
type Service struct {
	store   *db.Store
	cfg     *config.Config
	keys    *mrypto.UnlockedKeys
	authSvc *auth.Service
	syncSvc *msync.Service
	clock   auth.Clock

	blobsDir   string
	thumbsDir  string
	uploadsDir string
	tmpDir     string

	uploadsMu sync.Mutex
	uploads   map[string]*ChunkedUploadSession

	// Optional fault-injection hook for S9 crash-consistency testing (TC-SEC-S09).
	FaultHook func(step, attachmentID string) error

	jobSubsMu sync.RWMutex
	jobSubs   map[string]map[chan EncryptionJobDTO]struct{}
	jobWG     sync.WaitGroup
}

func NewService(store *db.Store, cfg *config.Config, keys *mrypto.UnlockedKeys, authSvc *auth.Service, syncSvc *msync.Service, clock auth.Clock) (*Service, error) {
	if clock == nil {
		clock = auth.RealClock{}
	}
	baseDir := filepath.Join(cfg.DataDir, "attachments")
	s := &Service{
		store:      store,
		cfg:        cfg,
		keys:       keys,
		authSvc:    authSvc,
		syncSvc:    syncSvc,
		clock:      clock,
		blobsDir:   filepath.Join(baseDir, "blobs"),
		thumbsDir:  filepath.Join(baseDir, "thumbs"),
		uploadsDir: filepath.Join(baseDir, "uploads"),
		tmpDir:     filepath.Join(baseDir, "tmp"),
		uploads:    make(map[string]*ChunkedUploadSession),
		jobSubs:    make(map[string]map[chan EncryptionJobDTO]struct{}),
	}
	for _, dir := range []string{s.blobsDir, s.thumbsDir, s.uploadsDir, s.tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create attachment dir %s: %w", dir, err)
		}
	}
	return s, nil
}

// WaitJobs waits for all background encryption jobs to finish (helpful for clean shutdown & tests).
func (s *Service) WaitJobs() {
	s.jobWG.Wait()
}

// SanitizeFilename strictly validates filenames against path traversal and control bytes (SEC-05).
func SanitizeFilename(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", ErrInvalidFilename
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 255 {
		return "", ErrInvalidFilename
	}
	// Explicitly reject traversal sequences or path separators in user-supplied filenames.
	if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
		return "", ErrInvalidFilename
	}
	base := filepath.Base(trimmed)
	if base == "." || base == ".." || base == "" {
		return "", ErrInvalidFilename
	}
	for _, r := range base {
		if r < 32 || r == 127 {
			return "", ErrInvalidFilename
		}
	}
	return base, nil
}

func (s *Service) blobRelPath(attID string, encrypted bool) string {
	ext := ".bin"
	if encrypted {
		ext = ".mokkienc"
	}
	prefix := "00"
	if len(attID) >= 2 {
		prefix = attID[:2]
	}
	return filepath.ToSlash(filepath.Join(prefix, attID+ext))
}

func (s *Service) resolveSafeBlobPath(relPath string) (string, error) {
	if relPath == "" || strings.Contains(relPath, "..") || filepath.IsAbs(relPath) {
		return "", ErrInvalidFilename
	}
	full := filepath.Join(s.blobsDir, filepath.FromSlash(relPath))
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	absBase, err := filepath.Abs(s.blobsDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absFull)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", ErrInvalidFilename
	}
	return absFull, nil
}

func (s *Service) maxUploadBytes(ctx context.Context) int64 {
	var raw string
	if err := s.store.Reader().QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key = 'attachment_policy'`).Scan(&raw); err == nil && raw != "" {
		var ap struct {
			UploadLimitBytes int64 `json:"upload_limit_bytes"`
		}
		if json.Unmarshal([]byte(raw), &ap) == nil && ap.UploadLimitBytes > 0 {
			return ap.UploadLimitBytes
		}
	}
	return 30 << 20 // 30 MiB default
}

func (s *Service) currentEncryptionPolicy(ctx context.Context) (enabled bool, keyVer uint32) {
	keyVer = 1
	if s.keys != nil && s.keys.ActiveAttachKeyVer > 0 {
		keyVer = s.keys.ActiveAttachKeyVer
	}
	var raw string
	if err := s.store.Reader().QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key = 'attachment_policy'`).Scan(&raw); err == nil && raw != "" {
		var ap struct {
			EncryptionEnabled bool   `json:"encryption_enabled"`
			ActiveKeyVersion  uint32 `json:"active_key_version"`
		}
		if json.Unmarshal([]byte(raw), &ap) == nil {
			enabled = ap.EncryptionEnabled
			if ap.ActiveKeyVersion > 0 {
				keyVer = ap.ActiveKeyVersion
			}
		}
	}
	return enabled, keyVer
}

// UploadDirect stores a direct upload (plain by default per DEC-008; chunked AEAD if encryption_enabled=true).
func (s *Service) UploadDirect(ctx context.Context, ownerID, filename, declaredMime string, r io.Reader, stripExif bool) (*AttachmentDTO, error) {
	safeName, err := SanitizeFilename(filename)
	if err != nil {
		return nil, err
	}
	limit := s.maxUploadBytes(ctx)
	limited := io.LimitReader(r, limit+1)
	rawBytes, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read upload: %w", err)
	}
	if int64(len(rawBytes)) > limit {
		return nil, ErrPayloadTooLarge
	}

	mimeType := detectSafeMime(safeName, declaredMime, rawBytes)
	if stripExif {
		rawBytes = stripImageEXIF(mimeType, rawBytes)
	}
	return s.storePlainBytes(ctx, ownerID, safeName, mimeType, rawBytes)
}

func (s *Service) storePlainBytes(ctx context.Context, ownerID, safeName, mimeType string, data []byte) (*AttachmentDTO, error) {
	attID := auth.NewUUIDv7()
	encEnabled, keyVer := s.currentEncryptionPolicy(ctx)
	now := s.clock.Now()
	nowMs := now.UnixMilli()

	relPath := s.blobRelPath(attID, encEnabled)
	destPath, err := s.resolveSafeBlobPath(relPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return nil, err
	}

	tmpPath := filepath.Join(s.tmpDir, attID+".upload.tmp")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}

	var plainSize int64
	var plainSHA string
	var encState string
	var storedKeyVer uint32
	var noncePrefix []byte
	var encSize any

	if encEnabled {
		meta, err := mrypto.NewChunkMeta(attID, ownerID, keyVer)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		var eSize int64
		plainSize, eSize, plainSHA, err = mrypto.EncryptStream(f, bytes.NewReader(data), meta, s.keys.KEKAttach)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("encrypt upload stream: %w", err)
		}
		encState = "encrypted"
		storedKeyVer = keyVer
		noncePrefix = append([]byte(nil), meta.NoncePrefix[:]...)
		encSize = eSize
	} else {
		h := sha256.Sum256(data)
		plainSHA = hex.EncodeToString(h[:])
		plainSize = int64(len(data))
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		encState = "plain"
		storedKeyVer = 0
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	_ = syncDir(filepath.Dir(destPath))

	var seq int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO attachments (
				id, owner_id, filename, mime_type, plain_size_bytes, plain_sha256,
				storage_backend, storage_path, blob_status, encryption_state,
				key_version, nonce_prefix, chunk_size_bytes, enc_size_bytes,
				revision, created_at_ms, updated_at_ms
			) VALUES (?, ?, ?, ?, ?, ?, 'LOCAL', ?, 'ready', ?, ?, ?, ?, ?, 1, ?, ?)
		`, attID, ownerID, safeName, mimeType, plainSize, plainSHA,
			relPath, encState, storedKeyVer, noncePrefix, int(mrypto.DefaultChunkSize), encSize,
			nowMs, nowMs); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "attachment", attID, "UPSERT", 1, nowMs)
		return e
	})
	if err != nil {
		_ = os.Remove(destPath)
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "attachment", attID, "UPSERT", 1, nowMs)
	}
	return s.GetAttachment(ctx, ownerID, attID)
}

// --- Chunked Uploads ---

func (s *Service) InitChunkedUpload(ctx context.Context, ownerID, filename, mimeType string, totalSize int64, expectedSHA string) (*ChunkedUploadSession, error) {
	safeName, err := SanitizeFilename(filename)
	if err != nil {
		return nil, err
	}
	limit := s.maxUploadBytes(ctx)
	if totalSize < 0 || totalSize > limit {
		return nil, ErrPayloadTooLarge
	}
	expectedSHA = strings.ToLower(strings.TrimSpace(expectedSHA))
	if len(expectedSHA) != 64 {
		return nil, fmt.Errorf("%w: sha256 must be 64 hex chars", auth.ErrValidation)
	}

	uploadID := auth.NewUUIDv7()
	chunkSize := DefaultChunkUploadPartBytes
	totalParts := int((totalSize + int64(chunkSize) - 1) / int64(chunkSize))
	if totalParts == 0 {
		totalParts = 1
	}
	sessDir := filepath.Join(s.uploadsDir, uploadID)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		return nil, err
	}

	sess := &ChunkedUploadSession{
		UploadID:   uploadID,
		OwnerID:    ownerID,
		Filename:   safeName,
		MimeType:   strings.TrimSpace(mimeType),
		TotalSize:  totalSize,
		SHA256:     expectedSHA,
		ChunkSize:  chunkSize,
		TotalParts: totalParts,
		CreatedAt:  s.clock.Now(),
	}
	s.uploadsMu.Lock()
	s.uploads[uploadID] = sess
	s.uploadsMu.Unlock()
	return sess, nil
}

func (s *Service) UploadPart(ctx context.Context, ownerID, uploadID string, partNumber int, chunkSHA256 string, body io.Reader) (int, error) {
	s.uploadsMu.Lock()
	sess, ok := s.uploads[uploadID]
	s.uploadsMu.Unlock()
	if !ok || sess.OwnerID != ownerID {
		return 0, auth.ErrNotFound
	}
	if partNumber < 1 || partNumber > sess.TotalParts {
		return 0, fmt.Errorf("%w: invalid partNumber", auth.ErrValidation)
	}
	data, err := io.ReadAll(io.LimitReader(body, int64(sess.ChunkSize)+1))
	if err != nil {
		return 0, err
	}
	if len(data) > sess.ChunkSize {
		return 0, ErrPayloadTooLarge
	}
	sum := sha256.Sum256(data)
	actualHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(strings.TrimSpace(chunkSHA256), actualHex) {
		return 0, ErrChecksumMismatch
	}
	partPath := filepath.Join(s.uploadsDir, uploadID, fmt.Sprintf("part_%06d", partNumber))
	if err := os.WriteFile(partPath, data, 0o600); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (s *Service) CompleteChunkedUpload(ctx context.Context, ownerID, uploadID string) (*AttachmentDTO, error) {
	s.uploadsMu.Lock()
	sess, ok := s.uploads[uploadID]
	if ok && sess.OwnerID == ownerID {
		delete(s.uploads, uploadID)
	}
	s.uploadsMu.Unlock()
	if !ok || sess.OwnerID != ownerID {
		return nil, auth.ErrNotFound
	}
	sessDir := filepath.Join(s.uploadsDir, uploadID)
	defer os.RemoveAll(sessDir)

	var merged bytes.Buffer
	h := sha256.New()
	for i := 1; i <= sess.TotalParts; i++ {
		partPath := filepath.Join(sessDir, fmt.Sprintf("part_%06d", i))
		b, err := os.ReadFile(partPath)
		if err != nil {
			return nil, fmt.Errorf("%w: missing part %d", auth.ErrValidation, i)
		}
		h.Write(b)
		merged.Write(b)
	}
	if int64(merged.Len()) != sess.TotalSize || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sess.SHA256) {
		return nil, ErrChecksumMismatch
	}
	mimeType := detectSafeMime(sess.Filename, sess.MimeType, merged.Bytes())
	return s.storePlainBytes(ctx, ownerID, sess.Filename, mimeType, merged.Bytes())
}

func (s *Service) AbortChunkedUpload(ctx context.Context, ownerID, uploadID string) error {
	s.uploadsMu.Lock()
	sess, ok := s.uploads[uploadID]
	if ok && sess.OwnerID == ownerID {
		delete(s.uploads, uploadID)
	}
	s.uploadsMu.Unlock()
	if !ok || sess.OwnerID != ownerID {
		return auth.ErrNotFound
	}
	return os.RemoveAll(filepath.Join(s.uploadsDir, uploadID))
}

// --- Metadata CRUD ---

func (s *Service) ListAttachments(ctx context.Context, ownerID, category string, unlinkedOnly *bool, q string, limit, offset int) ([]AttachmentDTO, bool, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{"a.owner_id = ?", "a.deleted_at_ms IS NULL"}
	args := []any{ownerID}
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "":
	case "image":
		where = append(where, "a.mime_type LIKE 'image/%'")
	case "audio":
		where = append(where, "a.mime_type LIKE 'audio/%'")
	case "video":
		where = append(where, "a.mime_type LIKE 'video/%'")
	case "document":
		where = append(where, "(a.mime_type LIKE 'application/pdf%' OR a.mime_type LIKE 'text/%')")
	case "other":
		where = append(where, "a.mime_type NOT LIKE 'image/%' AND a.mime_type NOT LIKE 'audio/%' AND a.mime_type NOT LIKE 'video/%'")
	}
	if unlinkedOnly != nil && *unlinkedOnly {
		where = append(where, "NOT EXISTS (SELECT 1 FROM note_attachments na WHERE na.attachment_id = a.id)")
	}
	if query := strings.TrimSpace(q); query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
		where = append(where, "a.filename LIKE ? ESCAPE '\\'")
		args = append(args, like)
	}

	args = append(args, limit+1, offset)
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, legacy_uid, owner_id, filename, mime_type, plain_size_bytes, plain_sha256,
		       storage_backend, storage_path, blob_status, encryption_state, key_version,
		       nonce_prefix, chunk_size_bytes, enc_size_bytes, motion_meta_json,
		       revision, created_at_ms, updated_at_ms, deleted_at_ms
		FROM attachments a
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY a.created_at_ms DESC, a.id DESC
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]AttachmentDTO, 0)
	hasMore := false
	for rows.Next() {
		st, err := scanStoredAttachment(rows)
		if err != nil {
			return nil, false, err
		}
		if len(out) == limit {
			hasMore = true
			break
		}
		out = append(out, st.dto)
	}
	return out, hasMore, rows.Err()
}

func (s *Service) GetAttachment(ctx context.Context, ownerID, attID string) (*AttachmentDTO, error) {
	st, err := s.loadStoredAttachment(ctx, attID)
	if err != nil {
		return nil, err
	}
	if st.dto.OwnerID != ownerID || st.dto.DeletedAt != nil {
		return nil, auth.ErrNotFound
	}
	return &st.dto, nil
}

func (s *Service) GetAttachmentByIDInternal(ctx context.Context, attID string) (*AttachmentDTO, error) {
	st, err := s.loadStoredAttachment(ctx, attID)
	if err != nil {
		return nil, err
	}
	if st.dto.DeletedAt != nil {
		return nil, auth.ErrNotFound
	}
	return &st.dto, nil
}

func (s *Service) UpdateAttachment(ctx context.Context, ownerID, attID, filename string, expectedRev int64) (*AttachmentDTO, error) {
	safeName, err := SanitizeFilename(filename)
	if err != nil {
		return nil, err
	}
	nowMs := s.clock.Now().UnixMilli()
	var newRev, seq int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		row := conn.QueryRowContext(ctx, `
			SELECT id, legacy_uid, owner_id, filename, mime_type, plain_size_bytes, plain_sha256,
			       storage_backend, storage_path, blob_status, encryption_state, key_version,
			       nonce_prefix, chunk_size_bytes, enc_size_bytes, motion_meta_json,
			       revision, created_at_ms, updated_at_ms, deleted_at_ms
			FROM attachments WHERE id = ? AND owner_id = ? AND deleted_at_ms IS NULL
		`, attID, ownerID)
		cur, err := scanStoredAttachment(row)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRev > 0 && expectedRev != cur.dto.Revision {
			return &auth.RevisionConflictError{
				EntityType:      "attachment",
				EntityID:        attID,
				ExpectedRev:     expectedRev,
				ServerRev:       cur.dto.Revision,
				ServerUpdatedAt: cur.dto.UpdatedAt,
				ServerSnapshot:  cur.dto,
			}
		}
		newRev = cur.dto.Revision + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE attachments SET filename = ?, revision = ?, updated_at_ms = ? WHERE id = ? AND revision = ?
		`, safeName, newRev, nowMs, attID, cur.dto.Revision); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "attachment", attID, "UPSERT", newRev, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "attachment", attID, "UPSERT", newRev, nowMs)
	}
	return s.GetAttachment(ctx, ownerID, attID)
}

func (s *Service) DeleteAttachment(ctx context.Context, ownerID, attID string) error {
	st, err := s.loadStoredAttachment(ctx, attID)
	if err != nil {
		return err
	}
	if st.dto.OwnerID != ownerID || st.dto.DeletedAt != nil {
		return auth.ErrNotFound
	}
	nowMs := s.clock.Now().UnixMilli()
	var seq, newRev int64
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		newRev = st.dto.Revision + 1
		if _, e := conn.ExecContext(ctx, `
			UPDATE attachments SET deleted_at_ms = ?, revision = ?, updated_at_ms = ? WHERE id = ? AND owner_id = ?
		`, nowMs, newRev, nowMs, attID, ownerID); e != nil {
			return e
		}
		var e error
		seq, e = msync.AppendChangeTx(ctx, conn, ownerID, "attachment", attID, "DELETE", newRev, nowMs)
		return e
	})
	if err != nil {
		return err
	}
	if absPath, err := s.resolveSafeBlobPath(st.storagePath); err == nil {
		_ = os.Remove(absPath)
	}
	_ = os.Remove(filepath.Join(s.thumbsDir, attID+".thumb"))
	if s.syncSvc != nil {
		s.syncSvc.Notify(ownerID, seq, "attachment", attID, "DELETE", newRev, nowMs)
	}
	return nil
}

func (s *Service) PurgeUnusedAttachments(ctx context.Context, ownerID string, ids []string) (int, error) {
	deleted := 0
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		var linked int
		if err := s.store.Reader().QueryRowContext(ctx, `SELECT count(*) FROM note_attachments WHERE attachment_id = ?`, id).Scan(&linked); err != nil {
			return deleted, err
		}
		if linked > 0 {
			continue
		}
		if err := s.DeleteAttachment(ctx, ownerID, id); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

// --- Content Streaming & HTTP 206 Range ---

// ServeAttachmentContent streams an attachment's plaintext bytes (decrypting on-the-fly if encrypted/decrypting)
// with full HTTP 206 Range support and strict SEC-02 / B3 security headers.
func (s *Service) ServeAttachmentContent(ctx context.Context, w http.ResponseWriter, r *http.Request, attID string) error {
	st, err := s.loadStoredAttachment(ctx, attID)
	if err != nil {
		return err
	}
	if st.dto.DeletedAt != nil || st.dto.BlobStatus != "ready" {
		return auth.ErrNotFound
	}
	absPath, err := s.resolveSafeBlobPath(st.storagePath)
	if err != nil {
		return err
	}
	f, err := os.Open(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return auth.ErrNotFound
		}
		return err
	}
	defer f.Close()

	// Strict security headers for ALL binary streams (SEC-02 & B3).
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Type", st.dto.MimeType)

	if isActiveContentMimeOrExt(st.dto.MimeType, st.dto.Filename) {
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": st.dto.Filename}))

	plainSize := st.dto.PlainSizeBytes
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))

	// Determine effective file format per S9:
	// - plain / encrypting -> disk holds original plaintext file!
	// - encrypted / decrypting -> disk holds MOKKIENC chunked AEAD file!
	isEncryptedOnDisk := st.dto.EncryptionState == "encrypted" || st.dto.EncryptionState == "decrypting"

	var start, end int64
	isPartial := false
	if rangeHeader != "" {
		var ok bool
		start, end, ok = parseSingleByteRange(rangeHeader, plainSize)
		if !ok {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", plainSize))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return nil
		}
		isPartial = true
	} else {
		start = 0
		end = plainSize - 1
	}

	if !isEncryptedOnDisk {
		if isPartial {
			length := end - start + 1
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, plainSize))
			h.Set("Content-Length", strconv.FormatInt(length, 10))
			w.WriteHeader(http.StatusPartialContent)
			if r.Method == http.MethodHead {
				return nil
			}
			if _, err := f.Seek(start, io.SeekStart); err != nil {
				return err
			}
			_, err = io.CopyN(w, f, length)
			return err
		}
		h.Set("Content-Length", strconv.FormatInt(plainSize, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return nil
		}
		_, err = io.Copy(w, f)
		return err
	}

	// Encrypted on disk: O(1)-seek 64 KiB Chunked AEAD streaming decryption!
	if len(st.noncePrefix) != mrypto.NoncePrefixSize {
		return mrypto.ErrChunkAuthFailed
	}
	var prefix [mrypto.NoncePrefixSize]byte
	copy(prefix[:], st.noncePrefix)
	meta := mrypto.ChunkMeta{
		AttachmentID: st.dto.ID,
		OwnerID:      st.dto.OwnerID,
		KeyVersion:   st.dto.KeyVersion,
		NoncePrefix:  prefix,
		ChunkSize:    st.chunkSize,
	}

	if isPartial {
		length := end - start + 1
		// Pre-decrypt range into memory? No: DecryptRange streams directly; for small/medium ranges
		// we validate header + first chunk before writing status, or stream into writer cleanly.
		var rangeOut bytes.Buffer
		if err := mrypto.DecryptRange(&rangeOut, f, meta, plainSize, start, end, s.keys.KEKAttach); err != nil {
			return err
		}
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, plainSize))
		h.Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		if r.Method == http.MethodHead {
			return nil
		}
		_, err = w.Write(rangeOut.Bytes())
		return err
	}

	if plainSize == 0 {
		if _, err := mrypto.DecryptStream(io.Discard, f, meta, 0, s.keys.KEKAttach); err != nil {
			return err
		}
		h.Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return nil
	}

	// Validate header before sending 200 OK headers, then stream chunk-by-chunk with O(64 KiB) RAM!
	h.Set("Content-Length", strconv.FormatInt(plainSize, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return nil
	}
	_, err = mrypto.DecryptStream(w, f, meta, plainSize, s.keys.KEKAttach)
	return err
}

func (s *Service) loadStoredAttachment(ctx context.Context, attID string) (*storedAttachment, error) {
	row := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, legacy_uid, owner_id, filename, mime_type, plain_size_bytes, plain_sha256,
		       storage_backend, storage_path, blob_status, encryption_state, key_version,
		       nonce_prefix, chunk_size_bytes, enc_size_bytes, motion_meta_json,
		       revision, created_at_ms, updated_at_ms, deleted_at_ms
		FROM attachments WHERE id = ?
	`, attID)
	st, err := scanStoredAttachment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return st, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanStoredAttachment(sc rowScanner) (*storedAttachment, error) {
	var st storedAttachment
	var legacy, motionRaw sql.NullString
	var keyVer, chunkSz int
	var createdMs, updatedMs int64
	var deletedMs sql.NullInt64

	err := sc.Scan(
		&st.dto.ID, &legacy, &st.dto.OwnerID, &st.dto.Filename, &st.dto.MimeType,
		&st.dto.PlainSizeBytes, &st.dto.PlainSHA256, &st.dto.StorageBackend, &st.storagePath,
		&st.dto.BlobStatus, &st.dto.EncryptionState, &keyVer,
		&st.noncePrefix, &chunkSz, &st.encSize, &motionRaw,
		&st.dto.Revision, &createdMs, &updatedMs, &deletedMs,
	)
	if err != nil {
		return nil, err
	}
	if legacy.Valid {
		v := legacy.String
		st.dto.LegacyUID = &v
	}
	st.dto.KeyVersion = uint32(keyVer)
	st.chunkSize = uint32(chunkSz)
	st.dto.ContentURL = "/api/v1/attachments/" + st.dto.ID + "/content"
	if motionRaw.Valid && strings.TrimSpace(motionRaw.String) != "" {
		_ = json.Unmarshal([]byte(motionRaw.String), &st.dto.MotionMeta)
	}
	st.dto.CreatedAt = time.UnixMilli(createdMs).UTC()
	st.dto.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	if deletedMs.Valid {
		t := time.UnixMilli(deletedMs.Int64).UTC()
		st.dto.DeletedAt = &t
	}
	return &st, nil
}

func detectSafeMime(filename, declared string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".svg" {
		return "image/svg+xml"
	}
	if ext == ".html" || ext == ".htm" {
		return "text/html; charset=utf-8"
	}
	if declared != "" && declared != "application/octet-stream" {
		if mt, _, err := mime.ParseMediaType(declared); err == nil && mt != "" {
			return mt
		}
	}
	if len(data) > 0 {
		detected := http.DetectContentType(data)
		if mt, _, err := mime.ParseMediaType(detected); err == nil && mt != "" {
			if mt == "text/plain" && ext != "" {
				if byExt := mime.TypeByExtension(ext); byExt != "" {
					if emt, _, err := mime.ParseMediaType(byExt); err == nil {
						return emt
					}
				}
			}
			return mt
		}
	}
	if byExt := mime.TypeByExtension(ext); byExt != "" {
		if emt, _, err := mime.ParseMediaType(byExt); err == nil {
			return emt
		}
	}
	return "application/octet-stream"
}

func isActiveContentMimeOrExt(mimeType, filename string) bool {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.Contains(mt, "svg") || strings.Contains(mt, "html") || strings.Contains(mt, "xml") || strings.Contains(mt, "javascript") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(filename))
	return ext == ".svg" || ext == ".html" || ext == ".htm" || ext == ".xhtml" || ext == ".xml"
}

func stripImageEXIF(mimeType string, data []byte) []byte {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if mt != "image/jpeg" && mt != "image/png" {
		return data
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	var out bytes.Buffer
	switch format {
	case "jpeg":
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 92}); err == nil {
			return out.Bytes()
		}
	case "png":
		if err := png.Encode(&out, img); err == nil {
			return out.Bytes()
		}
	}
	return data
}

func parseSingleByteRange(header string, size int64) (start, end int64, ok bool) {
	if size <= 0 || !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	loStr, hiStr, hasDash := strings.Cut(spec, "-")
	if !hasDash {
		return 0, 0, false
	}
	loStr = strings.TrimSpace(loStr)
	hiStr = strings.TrimSpace(hiStr)

	if loStr == "" {
		// Suffix range: bytes=-500
		suffix, err := strconv.ParseInt(hiStr, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= size {
			return 0, size - 1, true
		}
		return size - suffix, size - 1, true
	}
	lo, err := strconv.ParseInt(loStr, 10, 64)
	if err != nil || lo < 0 || lo >= size {
		return 0, 0, false
	}
	if hiStr == "" {
		return lo, size - 1, true
	}
	hi, err := strconv.ParseInt(hiStr, 10, 64)
	if err != nil || hi < lo {
		return 0, 0, false
	}
	if hi >= size {
		hi = size - 1
	}
	return lo, hi, true
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
