package migration

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/crypto"
)

type encryptionPolicy struct {
	Enabled bool   `json:"encryption_enabled"`
	Version uint32 `json:"active_key_version"`
}

type blobPlan struct {
	id, owner, filename, mime, backend, status, rel, digest, state string
	size                                                           int64
	keyVersion                                                     uint32
	nonce                                                          []byte
	encSize                                                        any
	motion, external                                               any
	disposition, breakdown, warning                                string
	archivedBlob                                                   []byte
}

func (s *Service) attachmentPolicy(ctx context.Context) (encryptionPolicy, error) {
	var raw string
	var p encryptionPolicy
	p.Version = 1
	if s.keys != nil && s.keys.ActiveAttachKeyVer != 0 {
		p.Version = s.keys.ActiveAttachKeyVer
	}
	err := s.store.Reader().QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key='attachment_policy'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(raw), &p)
	if p.Enabled && (s.keys == nil || s.keys.KEKAttach == ([32]byte{}) || p.Version == 0) {
		return p, errors.New("attachment encryption key unavailable")
	}
	return p, err
}

func storageType(r legacyRow) string {
	t := strings.ToUpper(strings.TrimSpace(r.text("storage_type")))
	if t != "" {
		return t
	}
	if r["blob"] != nil {
		return "DATABASE"
	}
	if r.text("external_link") != "" {
		return "EXTERNAL"
	}
	if r.text("internal_path") != "" {
		return "LOCAL"
	}
	return "DATABASE"
}

func attachmentReference(r legacyRow) string {
	for _, name := range []string{"reference", "internal_path", "external_link"} {
		if s := r.text(name); s != "" {
			return s
		}
	}
	return ""
}

func blobKey(table, key string) string { return table + "\x00" + key }

func sanitizedFilename(raw string) string {
	name := path.Base(strings.ReplaceAll(raw, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return -1
		}
		return r
	}, name)
	name = strings.ReplaceAll(name, "..", "_")
	if safe, err := attachments.SanitizeFilename(name); err == nil {
		return safe
	}
	return "attachment"
}

func isDeferredAttachment(payload map[string]json.RawMessage, hasMemo bool) bool {
	_, theme := lookupRaw(payload, "themeImage", "theme_image")
	session := rawString(payload, "niannianSessionId", "niannian_session_id")
	return asBool(theme) || (session != "" && !hasMemo)
}

func (s *Service) stageAttachments(ctx context.Context, root *os.Root, legacy *sql.DB, sc *schema, graph *memoIndex, info snapshotInfo,
	job *Job, users map[int64]userPlan, policy encryptionPolicy) (map[string]blobPlan, []string, error) {
	if err := root.Mkdir("staged_blobs", 0700); err != nil {
		return nil, nil, err
	}
	plans := make(map[string]blobPlan)
	var publish []string
	for _, table := range []string{"attachment", "resource"} {
		err := sc.tables[table].each(ctx, legacy, false, func(r legacyRow, key string) error {
			existing, err := lookupMap(ctx, s.store.Reader(), sc.fingerprint, table, key)
			if err != nil || existing.id != "" {
				return err
			}
			owner := job.InitiatedBy
			if u, ok := users[r.integer("creator_id")]; ok {
				owner = u.id
			}
			obj := object(json.RawMessage(r.text("payload")))
			plan, err := s.planBlob(ctx, root, r, obj, owner, graph.rows[r.integer("memo_id")] != nil, info.AssetsDir, policy)
			if err != nil {
				return err
			}
			plans[blobKey(table, key)] = plan
			if plan.status == "ready" {
				publish = append(publish, plan.rel)
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return plans, publish, nil
}

func (s *Service) planBlob(ctx context.Context, root *os.Root, r legacyRow, obj map[string]json.RawMessage, owner string,
	hasMemo bool, assetDir string, policy encryptionPolicy) (blobPlan, error) {
	p := blobPlan{owner: owner, filename: sanitizedFilename(r.text("filename")), size: max(0, r.integer("size")),
		backend: "LOCAL", status: "missing_blob", state: "plain", mime: "application/octet-stream"}
	if declared, _, err := mime.ParseMediaType(r.text("type")); err == nil {
		p.mime = declared
	}
	if isDeferredAttachment(obj, hasMemo) {
		p.disposition = "policy"
		if storageType(r) == "LOCAL" {
			f, err := openAsset(assetDir, attachmentReference(r))
			switch {
			case errors.Is(err, ErrUnsafePath):
				p.warning = "UNSAFE_LOCAL_ATTACHMENT_PATH"
			case isMissingAsset(err):
				p.warning = "MISSING_LOCAL_ATTACHMENT"
			case err != nil:
				return p, err
			default:
				p.archivedBlob, err = io.ReadAll(contextReader{ctx, f})
				if err := errors.Join(err, f.Close()); err != nil {
					return p, err
				}
				if len(p.archivedBlob) == 0 && p.size > 0 {
					p.warning = "MISSING_LOCAL_ATTACHMENT"
				}
			}
		}
		return p, nil
	}
	id, err := newID()
	if err != nil {
		return p, err
	}
	p.id = id
	ref := attachmentReference(r)
	var reader io.Reader
	switch storageType(r) {
	case "DATABASE":
		var blob []byte
		switch b := r["blob"].(type) {
		case []byte:
			blob = b
		case string:
			blob = []byte(b)
		case nil:
			p.warning = "MISSING_ATTACHMENT_BLOB"
			p.breakdown = "databaseMissingBlob"
			return p, nil
		default:
			blob = []byte(r.text("blob"))
		}
		reader = bytes.NewReader(blob)
		p.breakdown = "databaseBlob"
	case "LOCAL":
		f, err := openAsset(assetDir, ref)
		if errors.Is(err, ErrUnsafePath) {
			p.disposition, p.warning = "orphan", "UNSAFE_LOCAL_ATTACHMENT_PATH"
			return p, nil
		}
		if isMissingAsset(err) {
			p.warning, p.breakdown = "MISSING_LOCAL_ATTACHMENT", "localMissingBlob"
			return p, nil
		}
		if err != nil {
			return p, err
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil {
			return p, err
		}
		if stat.Size() == 0 && p.size > 0 {
			p.warning, p.breakdown = "MISSING_LOCAL_ATTACHMENT", "localMissingBlob"
			return p, nil
		}
		reader = f
		p.breakdown = "localReady"
	case "S3":
		p.backend, p.status, p.breakdown = "S3", "external", "s3MetadataOnly"
		_, raw := lookupRaw(obj, "s3Object", "s3_object")
		s3 := object(raw)
		_, config := lookupRaw(s3, "s3Config", "s3_config")
		conf := object(config)
		meta := map[string]any{}
		if raw != nil && s3 != nil {
			meta = cleanValue(raw).(map[string]any)
		}
		for _, key := range []string{"bucket", "endpoint", "region"} {
			value := rawString(conf, key)
			if value == "" {
				value = rawString(s3, key)
			}
			if value != "" {
				meta[key] = cleanValue(value)
			}
		}
		if ref = safeURL(ref, true); ref != "" {
			meta["reference"] = ref
		}
		p.rel = rawString(s3, "key")
		if strings.Contains(p.rel, "://") {
			p.rel = safeURL(p.rel, true)
		}
		if p.rel == "" {
			p.rel = ref
		}
		p.external, err = jsonText(meta)
		return p, err
	case "EXTERNAL":
		p.backend, p.status, p.breakdown = "EXTERNAL", "external", "externalUrl"
		p.rel = safeURL(ref, false)
		if p.rel == "" {
			p.disposition, p.warning = "orphan", "UNSAFE_EXTERNAL_ATTACHMENT_URL"
		}
		return p, nil
	default:
		p.disposition, p.warning = "orphan", "UNKNOWN_ATTACHMENT_STORAGE"
		return p, nil
	}

	p.status = "ready"
	ext := ".bin"
	if policy.Enabled {
		ext = ".mokkienc"
	}
	p.rel = id[:2] + "/" + id + ext
	if err := root.MkdirAll(filepath.Join("staged_blobs", id[:2]), 0700); err != nil {
		return p, err
	}
	rel := filepath.Join("staged_blobs", filepath.FromSlash(p.rel))
	out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return p, err
	}
	var meta crypto.ChunkMeta
	err = func() error {
		in := bufio.NewReader(contextReader{ctx, reader})
		if r.text("type") == "" {
			data, err := in.Peek(512)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			p.mime = http.DetectContentType(data)
		}
		if policy.Enabled {
			meta, err = crypto.NewChunkMeta(id, owner, policy.Version)
			if err != nil {
				return err
			}
			var encSize int64
			p.size, encSize, p.digest, err = crypto.EncryptStream(out, in, meta, s.keys.KEKAttach)
			p.encSize, p.state, p.keyVersion, p.nonce = encSize, "encrypted", policy.Version, meta.NoncePrefix[:]
		} else {
			hash := sha256.New()
			p.size, err = io.Copy(io.MultiWriter(out, hash), in)
			p.digest = hex.EncodeToString(hash.Sum(nil))
		}
		if err != nil {
			return err
		}
		return out.Sync()
	}()
	if err := errors.Join(err, out.Close()); err != nil {
		return p, err
	}
	if r["size"] != nil && r.integer("size") != p.size {
		p.warning = "ATTACHMENT_SIZE_MISMATCH"
	}
	f, err := root.Open(rel)
	if err != nil {
		return p, err
	}
	var digest string
	if policy.Enabled {
		digest, err = crypto.DecryptStream(io.Discard, contextReader{ctx, f}, meta, p.size, s.keys.KEKAttach)
		err = errors.Join(err, f.Close())
	} else {
		digest, err = fileDigest(ctx, f)
	}
	if err == nil && digest != p.digest {
		err = errors.New("staged attachment checksum mismatch")
	}
	return p, err
}

func (m *importer) importAttachment(table, key string, r legacyRow) (mapped, string, error) {
	p, ok := m.blobs[blobKey(table, key)]
	if !ok {
		return mapped{}, "", errors.New("missing staged attachment plan")
	}
	if p.warning != "" {
		m.warnings[p.warning]++
	}
	if p.disposition == "orphan" {
		return mapped{}, "orphan", nil
	}
	if p.disposition == "policy" {
		raw := archiveRow(table, r)
		if p.archivedBlob != nil {
			raw["local_blob"] = cleanValue(p.archivedBlob)
		}
		result, err := m.extension(table, key, "deferred_feature", mapped{}, raw)
		return result, "policy", err
	}
	result := mapped{"attachments", p.id}
	obj, err := m.payload(table, key, "payload", r, result)
	if err != nil {
		return mapped{}, "", err
	}
	if motion := take(obj, "motionMedia", "motion_media"); motion != nil {
		p.motion, err = jsonText(cleanValue(motion))
		if err != nil {
			return mapped{}, "", err
		}
	}
	if p.backend == "S3" {
		take(obj, "s3Object", "s3_object")
		m.report.SecurityActions.RedactedExternalSecrets = append(m.report.SecurityActions.RedactedExternalSecrets, "attachment.s3Object")
	}
	created, updated := r.times(m.now)
	if err := m.exec(`INSERT INTO attachments(id,legacy_uid,owner_id,filename,mime_type,plain_size_bytes,plain_sha256,storage_backend,
		storage_path,blob_status,encryption_state,key_version,nonce_prefix,enc_size_bytes,motion_meta_json,external_meta_json,created_at_ms,updated_at_ms)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.id, r.text("uid"), p.owner, p.filename, p.mime, p.size, p.digest, p.backend,
		p.rel, p.status, p.state, p.keyVersion, p.nonce, p.encSize, p.motion, p.external, created, updated); err != nil {
		return mapped{}, "", err
	}
	if err := m.archiveJSON(table, key, result, obj); err != nil {
		return mapped{}, "", err
	}
	if err := m.author(table, key, r.integer("creator_id"), result); err != nil {
		return mapped{}, "", err
	}
	ref := attachmentReference(r)
	if p.backend == "S3" || p.backend == "EXTERNAL" {
		ref = safeURL(ref, p.backend == "S3")
	}
	if _, err := m.extension(table, key, "deferred_feature", result, map[string]any{
		"legacy_attachment_meta": map[string]any{"filename": r.text("filename"), "size": r["size"], "type": r["type"],
			"storage_type": r["storage_type"], "reference": ref, "id": r["id"]},
	}); err != nil {
		return mapped{}, "", err
	}
	counter := m.counter("attachments")
	if counter.Breakdown == nil {
		counter.Breakdown = make(map[string]int)
	}
	counter.Breakdown[p.breakdown]++
	if p.status == "ready" {
		m.report.IntegrityVerification.AttachmentBytesVerifiedCount++
	}
	if p.warning == "ATTACHMENT_SIZE_MISMATCH" {
		m.report.IntegrityVerification.AttachmentBytesMismatchCount++
	}
	if r["memo_id"] != nil {
		note := m.memos[r.integer("memo_id")]
		if note.table == "notes" {
			if err := m.exec(`INSERT INTO note_attachments(note_id,attachment_id,created_at_ms) VALUES (?,?,?)`, note.id, p.id, created); err != nil {
				return mapped{}, "", err
			}
			if err := m.record(table+".memo_id", key, mapped{"note_attachments", note.id + ":" + p.id}, contentDigest(r["memo_id"])); err != nil {
				return mapped{}, "", err
			}
			if err := m.touchRoot(note.id); err != nil {
				return mapped{}, "", err
			}
		} else {
			counter.Breakdown["detachedOrphanMemo"]++
			m.warnings["DETACHED_ATTACHMENT"]++
			assoc := map[string]any{"memo_id": r["memo_id"]}
			if note.table == "note_comments" {
				assoc["targetCommentId"] = note.id
			}
			if _, err := m.extension(table, key, "deferred_feature", result, assoc); err != nil {
				return mapped{}, "", err
			}
		}
	}
	return result, "", m.change(p.owner, "attachment", p.id, 1)
}
