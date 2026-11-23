package migration

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const attachmentColumns = "id uid creator_id created_ts updated_ts filename blob type size memo_id storage_type reference internal_path external_link payload"

var knownColumns = map[string]string{
	"user":           "id username role row_status email nickname description avatar_url created_ts updated_ts password_hash",
	"memo":           "id uid creator_id created_ts updated_ts row_status content visibility pinned payload",
	"memo_relation":  "memo_id related_memo_id type created_ts",
	"memo_organizer": "memo_id user_id pinned",
	"attachment":     attachmentColumns, "resource": attachmentColumns,
	"reaction":       "id creator_id content_id reaction_type created_ts",
	"memo_share":     "id uid memo_id creator_id created_ts updated_ts expires_ts",
	"user_setting":   "user_id key value",
	"system_setting": "name value description",
	"inbox":          "id sender_id receiver_id status message created_ts",
	"idp":            "id uid name type identifier_filter config",
	"user_identity":  "id user_id provider extern_uid created_ts updated_ts",
	"tag":            "id creator_id user_id name created_ts",
}

func hasColumn(list, name string) bool { return slices.Contains(strings.Fields(list), name) }

func secretName(name string) bool {
	name = normalizeKey(name)
	switch name {
	case "password", "passwd", "passwordhash", "passwordalgo", "secret", "secretkey", "secretciphertext", "secretnonce",
		"apikey", "accesskey", "accesskeyid", "accesskeysecret", "awsaccesskeyid", "awssecretaccesskey", "secretaccesskey", "smtpusernamepassword", "smtppassword",
		"clientsecret", "clientsecretvalue", "token", "tokens", "tokenhash", "refreshtoken", "refreshtokens", "refreshtokenhash",
		"personalaccesstoken", "personalaccesstokens", "accesstoken", "accesstokens", "idtoken", "authorization", "credential", "credentials",
		"recoverycodes", "recoverycode", "recoverycodehash", "codehash", "privatekey", "signingkey", "additionalScript", "additionalscript",
		"twofactor", "totp", "totpsecret", "bearertoken", "webhooksecret", "authorizationheader", "authorizationheaders":
		return true
	}
	return strings.Contains(name, "password") || strings.HasSuffix(name, "secret") || strings.HasSuffix(name, "secrets") || strings.HasSuffix(name, "apikey")
}

func normalizeKey(key string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
}

func cleanValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, item := range v {
			if !secretName(name) {
				out[name] = cleanValue(item)
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, cleanValue(item))
		}
		return out
	case string:
		if !utf8.ValidString(v) {
			return map[string]string{"$sqliteType": "text", "base64": base64.StdEncoding.EncodeToString([]byte(v))}
		}
		// Custom columns sometimes embed a JSON object or array as SQLite TEXT.
		t := strings.TrimSpace(v)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			dec := json.NewDecoder(strings.NewReader(t))
			dec.UseNumber()
			var nested any
			if json.Valid([]byte(t)) && dec.Decode(&nested) == nil {
				filtered := cleanValue(nested)
				before, _ := json.Marshal(nested)
				after, _ := json.Marshal(filtered)
				if string(before) != string(after) {
					return string(after)
				}
			}
		}
		if safe := safeURL(v, true); safe != "" {
			return safe
		}
		if suspiciousRaw(v) {
			return "[redacted]"
		}
		return v
	case json.RawMessage:
		var decoded any
		dec := json.NewDecoder(strings.NewReader(string(v)))
		dec.UseNumber()
		if dec.Decode(&decoded) != nil {
			return nil
		}
		return cleanValue(decoded)
	case []byte:
		// BLOB remains Base64, with its SQLite type tagged to distinguish it from TEXT.
		return map[string]string{"$sqliteType": "blob", "base64": base64.StdEncoding.EncodeToString(v)}
	case float64:
		if math.IsInf(v, 0) {
			return map[string]string{"$sqliteType": "real", "value": strconv.FormatFloat(v, 'g', -1, 64)}
		}
	}
	return value
}

func suspiciousRaw(s string) bool {
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "bearer ") || strings.HasPrefix(lower, "basic ") {
		return true
	}
	// Detect credential-like keys in malformed JSON without logging the raw column.
	for _, part := range strings.Split(s, ":") {
		part = strings.TrimSpace(part)
		if i := strings.LastIndexAny(part, "{,"); i >= 0 {
			part = strings.TrimSpace(part[i+1:])
		}
		if secretName(strings.Trim(part, " \"'")) {
			return true
		}
	}
	return false
}

func archiveRow(table string, r legacyRow) map[string]any {
	out := make(map[string]any, len(r))
	for k, v := range r {
		if secretName(k) {
			continue
		}
		if table == "attachment" || table == "resource" {
			storage := storageType(r)
			if (storage == "S3" || storage == "EXTERNAL") && (k == "reference" || k == "external_link") {
				out[k] = safeURL(r.text(k), storage == "S3")
				continue
			}
			if storage == "S3" && k == "payload" && !json.Valid([]byte(r.text(k))) {
				out[k] = "[redacted]"
				continue
			}
		}
		if table == "memo" && k == "content" {
			if text, ok := v.(string); ok && utf8.ValidString(text) {
				out[k] = text
				continue
			}
		}
		out[k] = cleanValue(v)
	}
	return out
}

func safeURL(raw string, s3 bool) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && !(s3 && u.Scheme == "s3")) {
		return ""
	}
	u.User = nil
	q := u.Query()
	removed := false
	for key := range q {
		n := normalizeKey(key)
		if secretName(key) || strings.HasPrefix(n, "xamz") || n == "signature" || n == "sig" {
			q.Del(key)
			removed = true
		}
	}
	if removed {
		u.RawQuery = q.Encode()
	}
	if u.Fragment != "" && (s3 || suspiciousRaw(u.Fragment) || strings.Contains(u.Fragment, "=")) {
		u.Fragment = ""
	}
	return u.String()
}

func lookupRaw(obj map[string]json.RawMessage, names ...string) (string, json.RawMessage) {
	for _, n := range names {
		if value, ok := obj[n]; ok {
			return n, value
		}
	}
	return "", nil
}

func take(obj map[string]json.RawMessage, names ...string) json.RawMessage {
	k, v := lookupRaw(obj, names...)
	delete(obj, k)
	return v
}

func rawString(obj map[string]json.RawMessage, names ...string) string {
	_, raw := lookupRaw(obj, names...)
	return asString(raw)
}

func asString(raw json.RawMessage) string {
	var v string
	_ = json.Unmarshal(raw, &v)
	return v
}

func asBool(raw json.RawMessage) bool {
	var v bool
	_ = json.Unmarshal(raw, &v)
	return v
}

func object(raw json.RawMessage) map[string]json.RawMessage {
	var v map[string]json.RawMessage
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

func legacyRole(role string) string {
	if strings.EqualFold(role, "HOST") || strings.EqualFold(role, "ADMIN") {
		return "ADMIN"
	}
	return "USER"
}

func visibility(v string) string {
	switch strings.ToUpper(v) {
	case "PUBLIC":
		return "PUBLIC"
	case "PROTECTED":
		return "PROTECTED"
	default:
		return "PRIVATE"
	}
}

func (r legacyRow) millis(key string, fallback int64) int64 {
	if r[key] == nil {
		return fallback
	}
	seconds := r.integer(key)
	if seconds > math.MaxInt64/1000 || seconds < math.MinInt64/1000 {
		return fallback
	}
	return seconds * 1000
}

func (r legacyRow) times(now int64) (int64, int64) {
	created := r.millis("created_ts", now)
	return created, r.millis("updated_ts", created)
}

type mapped struct{ table, id string }

type memoTarget struct {
	mapped
	owner, root string
}

type extensionField struct{ kind, table, name string }

type importer struct {
	ctx             context.Context
	conn            *sql.Conn
	legacy          *sql.DB
	schema          *schema
	job             *Job
	opts            ExecuteOptions
	report          *Report
	now             int64
	graph           *memoIndex
	users           map[int64]userPlan
	memos           map[int64]memoTarget
	blobs           map[string]blobPlan
	hints           map[string]msync.SyncHint
	warnings        map[string]int
	importedNotes   map[mapped]string
	extensionFields map[extensionField]int
	progress        func(entity string, percent int)
}

func (m *importer) run() error {
	order := []string{"user", "memo", "memo_relation", "attachment", "resource", "reaction", "memo_share", "tag",
		"user_setting", "system_setting", "memo_organizer", "inbox", "idp", "user_identity"}
	for i, name := range order {
		if m.progress != nil {
			entity := rowEntity(name, nil)
			if name == "memo" {
				entity = "notes"
			}
			m.progress(entity, 35+i*40/len(order))
		}
		if name == "memo" {
			if err := m.importMemos(); err != nil {
				return err
			}
			continue
		}
		if err := m.schema.tables[name].each(m.ctx, m.legacy, false, func(row legacyRow, key string) error { return m.importRow(name, key, row) }); err != nil {
			return err
		}
	}
	if m.progress != nil {
		m.progress("extensionRows", 75)
	}
	for _, name := range sortedKeys(m.schema.tables) {
		if slices.Contains(order, name) {
			continue
		}
		if err := m.schema.tables[name].each(m.ctx, m.legacy, false, func(row legacyRow, key string) error { return m.importRow(name, key, row) }); err != nil {
			return err
		}
	}
	return nil
}

func (m *importer) counter(name string) *Counts {
	if m.report.Summary[name] == nil {
		m.report.Summary[name] = &Counts{}
	}
	return m.report.Summary[name]
}

func lookupMap(ctx context.Context, q queryer, fp, table, key string) (mapped, error) {
	var result mapped
	err := q.QueryRowContext(ctx, `SELECT target_table,target_id FROM import_entity_map WHERE source_fingerprint=? AND source_table=? AND source_key=?`, fp, table, key).
		Scan(&result.table, &result.id)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	return result, err
}

func (m *importer) record(table, key string, result mapped, contentHash string) error {
	if err := m.exec(`INSERT INTO import_entity_map(source_fingerprint,source_table,source_key,target_table,target_id,import_job_id,created_at_ms)
		VALUES (?,?,?,?,?,?,?)`, m.schema.fingerprint, table, key, result.table, result.id, m.job.ID, m.now); err != nil {
		return err
	}
	// The baseline map schema has no content_hash column. Keep it beside the map in the same transaction.
	_, err := m.extension("@mapping:"+table, key, "deferred_feature", result, map[string]string{"content_hash": contentHash})
	return err
}

func contentDigest(value any) string {
	raw, _ := json.Marshal(value)
	return shaBytes(raw)
}

func (m *importer) exec(query string, args ...any) error {
	_, err := m.conn.ExecContext(m.ctx, query, args...)
	return err
}

func (m *importer) change(owner, kind, id string, rev int64) error {
	seq, err := msync.AppendChangeTx(m.ctx, m.conn, owner, kind, id, "UPSERT", rev, m.now)
	if err == nil {
		m.hints[owner] = msync.SyncHint{Seq: seq, EntityType: kind, EntityID: id, Op: "upsert", Revision: rev, OccurredAt: time.UnixMilli(m.now).UTC().Format(time.RFC3339Nano)}
	}
	return err
}

func (m *importer) extension(table, key, kind string, target mapped, raw any) (mapped, error) {
	id, err := newID()
	if err != nil {
		return mapped{}, err
	}
	payload, err := jsonText(raw)
	if err != nil {
		return mapped{}, err
	}
	var targetTable, targetID any
	if target.id != "" {
		targetTable, targetID = target.table, target.id
	}
	err = m.exec(`INSERT INTO legacy_import_extensions(id,import_job_id,source_kind,source_table,source_key,target_entity_type,
		target_entity_id,extension_kind,raw_payload_json,created_at_ms) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, m.job.ID, m.schema.kind, table, key, targetTable, targetID, kind, payload, m.now)
	if err == nil {
		m.report.ExtensionsArchived.Counts[kind]++
		if kind == "unknown_table" {
			m.extensionFields[extensionField{kind, table, ""}]++
		}
	}
	return mapped{"legacy_import_extensions", id}, err
}

func (m *importer) unknownColumns(table, key string, r legacyRow, target mapped) error {
	known := knownColumns[table]
	if known == "" {
		return nil
	}
	extra := map[string]any{}
	for field, v := range r {
		if !hasColumn(known, field) && !secretName(field) {
			extra[field] = cleanValue(v)
			entry := extensionField{"unknown_column", table, field}
			m.extensionFields[entry] += 0
			if v != nil {
				m.extensionFields[entry]++
			}
		}
	}
	if len(extra) == 0 {
		return nil
	}
	_, err := m.extension(table, key, "unknown_column", target, extra)
	return err
}

func (m *importer) archiveJSON(table, key string, target mapped, obj map[string]json.RawMessage) error {
	out := map[string]any{}
	for name, raw := range obj {
		if !secretName(name) {
			out[name] = cleanValue(raw)
			m.extensionFields[extensionField{"unknown_json_keys", table, name}]++
		}
	}
	if len(out) == 0 {
		return nil
	}
	_, err := m.extension(table, key, "unknown_json_keys", target, out)
	return err
}

func (m *importer) payload(table, key, column string, r legacyRow, target mapped) (map[string]json.RawMessage, error) {
	raw := r.text(column)
	if raw == "" || raw == "null" {
		return map[string]json.RawMessage{}, nil
	}
	obj := object(json.RawMessage(raw))
	if obj != nil {
		return obj, nil
	}
	m.warnings["MALFORMED_LEGACY_JSON"]++
	var safe any = raw
	if suspiciousRaw(raw) || table == "idp" || table == "system_setting" || table == "user_setting" ||
		((table == "attachment" || table == "resource") && storageType(r) == "S3") {
		safe = "[redacted]"
	}
	_, err := m.extension(table, key, "unknown_json_keys", target, map[string]any{"malformed_" + column: safe})
	return map[string]json.RawMessage{}, err
}

func (m *importer) owner(old int64) string {
	if u, ok := m.users[old]; ok {
		return u.id
	}
	return m.job.InitiatedBy
}

func (m *importer) author(table, key string, old int64, target mapped) error {
	raw := map[string]any{"legacyCreatorId": old}
	if u, ok := m.users[old]; ok {
		raw["username"], raw["nickname"], raw["role"] = u.row.text("username"), u.row.text("nickname"), legacyRole(u.row.text("role"))
	} else {
		raw["orphanCreator"] = true
		m.warnings["ORPHAN_CREATOR_MAPPED_TO_ADMIN"]++
	}
	_, err := m.extension(table, key, "deferred_feature", target, map[string]any{"legacy_author_meta": raw})
	return err
}

func rowEntity(table string, r legacyRow) string {
	switch table {
	case "user":
		return "users"
	case "memo_relation":
		if strings.EqualFold(r.text("type"), "COMMENT") {
			return "commentRelations"
		}
		return "links"
	case "attachment", "resource":
		return "attachments"
	case "reaction":
		return "reactions"
	case "memo_share":
		return "shares"
	case "tag":
		return "tags"
	case "user_setting":
		return "userSettings"
	case "system_setting":
		return "systemSettings"
	default:
		return "extensionRows"
	}
}

func (m *importer) importRow(table, key string, r legacyRow) error {
	c := m.counter(rowEntity(table, r))
	// Security exclusions get no source-to-target record or archive entry.
	if isCredentialTable(table) || (table == "user_setting" && isCredentialSetting(r.text("key"))) {
		m.report.PolicyExclusions["credentials"]++
		switch normalizeKey(r.text("key")) {
		case "twofactor":
			m.report.SecurityActions.LegacyTwoFactorRequiresRebindCount++
		case "refreshtokens", "personalaccesstokens":
			m.report.SecurityActions.LegacyTokensDiscarded = true
		}
		return nil
	}
	c.SourceCount++
	result, err := lookupMap(m.ctx, m.conn, m.schema.fingerprint, table, key)
	if err != nil {
		return err
	}
	if result.id != "" {
		c.SkippedIdempotentCount++
		switch table {
		case "user_setting", "system_setting":
			return m.countSkippedDerived(table, r)
		}
		return nil
	}
	var disposition string
	switch table {
	case "user":
		result, err = m.importUser(key, r)
	case "memo_relation":
		result, disposition, err = m.importRelation(key, r)
	case "attachment", "resource":
		result, disposition, err = m.importAttachment(table, key, r)
	case "reaction":
		result, disposition, err = m.importReaction(key, r)
	case "memo_share":
		result, disposition, err = m.importShare(key, r)
	case "tag":
		result, err = m.importTag(key, r)
	case "user_setting":
		result, err = m.importUserSetting(key, r)
	case "system_setting":
		result, err = m.importSystemSetting(key, r)
	case "memo_organizer":
		note := m.memos[r.integer("memo_id")]
		if note.id == "" {
			disposition = "orphan"
		} else {
			result, err = m.extension(table, key, "deferred_feature", note.mapped, archiveRow(table, r))
		}
	case "inbox", "idp", "user_identity", "webhook", "activity", "migration_history":
		result, err = m.archiveDeferred(table, key, r)
	default:
		kind := "unknown_table"
		if isChouchouExtension(table) {
			kind = "deferred_feature"
		}
		result, err = m.extension(table, key, kind, mapped{}, archiveRow(table, r))
	}
	if err != nil {
		return err
	}
	switch disposition {
	case "orphan":
		c.QuarantinedOrphanCount++
		if result.id == "" {
			result, err = m.extension(table, key, "quarantined_orphan", mapped{}, archiveRow(table, r))
		}
	case "policy":
		if c.Breakdown == nil {
			c.Breakdown = make(map[string]int)
		}
		c.Breakdown["archivedByPolicy"]++
		c.ImportedCount++
	default:
		c.ImportedCount++
	}
	if err != nil {
		return err
	}
	if result.id == "" {
		return fmt.Errorf("missing migration mapping for %s", table)
	}
	if err := m.unknownColumns(table, key, r, result); err != nil {
		return err
	}
	return m.record(table, key, result, contentDigest(archiveRow(table, r)))
}

func isChouchouExtension(table string) bool {
	switch table {
	case "niannian_session", "niannian_message", "niannian_draft", "niannian_session_image", "niannian_confirmation", "niannian_confirmation_image",
		"ledger_record", "ledger_tag", "ledger_request", "ledger_tombstone", "user_theme", "theme_asset":
		return true
	}
	return false
}

func isCredentialTable(table string) bool {
	switch normalizeKey(table) {
	case "cryptokey", "cryptokeyslot", "aicredential", "refreshtoken", "refreshtokens", "personalaccesstoken", "personalaccesstokens", "twofactor", "usertotp", "userrecoverycodes", "sessions":
		return true
	}
	return false
}

func isCredentialSetting(key string) bool {
	switch normalizeKey(key) {
	case "refreshtokens", "personalaccesstokens", "twofactor", "totp", "recoverycodes":
		return true
	}
	return false
}

func (m *importer) importMemos() error {
	for _, id := range m.graph.sequence {
		if _, comment := m.graph.parent[id]; comment {
			continue
		}
		if err := m.importMemo(id, false, false); err != nil {
			return err
		}
	}
	ordered, bad := m.graph.comments()
	for _, id := range ordered {
		if err := m.importMemo(id, true, false); err != nil {
			return err
		}
	}
	for _, id := range m.graph.sequence {
		if bad[id] {
			if err := m.importMemo(id, true, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *importer) importMemo(old int64, comment, orphan bool) error {
	r, key := m.graph.rows[old], m.graph.keys[old]
	entity := "notes"
	if comment {
		entity = "comments"
	}
	c := m.counter(entity)
	c.SourceCount++
	result, err := lookupMap(m.ctx, m.conn, m.schema.fingerprint, "memo", key)
	if err != nil {
		return err
	}
	owner := m.owner(r.integer("creator_id"))
	content := r.text("content")
	target := memoTarget{mapped: result, owner: owner, root: result.id}
	if result.id != "" {
		c.SkippedIdempotentCount++
		if result.table != "notes" && result.table != "note_comments" {
			return nil
		}
		var current string
		var rows scanner
		if result.table == "notes" {
			rows = m.conn.QueryRowContext(m.ctx, `SELECT owner_id,content_md FROM notes WHERE id=?`, result.id)
			err = rows.Scan(&target.owner, &current)
		} else {
			rows = m.conn.QueryRowContext(m.ctx, `SELECT author_id,content_md,note_id FROM note_comments WHERE id=?`, result.id)
			err = rows.Scan(&target.owner, &current, &target.root)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		m.memos[old] = target
		var original string
		err = m.conn.QueryRowContext(m.ctx, `SELECT e.raw_payload_json FROM legacy_import_extensions e
			JOIN import_entity_map im ON im.import_job_id=e.import_job_id AND '@mapping:'||im.source_table=e.source_table AND im.source_key=e.source_key
			WHERE im.source_fingerprint=? AND im.source_table='memo' AND im.source_key=? AND e.target_entity_id=?
			AND e.extension_kind='deferred_feature' LIMIT 1`,
			m.schema.fingerprint, key, result.id).Scan(&original)
		hash := shaBytes([]byte(content))
		if err == nil {
			var originalHash struct {
				Hash string `json:"content_hash"`
			}
			if err := json.Unmarshal([]byte(original), &originalHash); err != nil {
				return err
			}
			hash = originalHash.Hash
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if hash != shaBytes([]byte(current)) {
			c.ModifiedInTargetCount++
		}
		if result.table == "notes" {
			tags := memoTags(object(json.RawMessage(r.text("payload"))), notes.ParseMarkdown(content).Tags)
			return m.recordMemoTags(key, target, tags, 0, true)
		}
		return nil
	}
	if comment && m.memos[m.graph.parent[old]].root == "" {
		orphan = true
	}
	if orphan {
		c.QuarantinedOrphanCount++
		archived, err := m.extension("memo", key, "quarantined_orphan", mapped{}, archiveRow("memo", r))
		if err != nil {
			return err
		}
		return m.record("memo", key, archived, shaBytes([]byte(content)))
	}
	id, err := newID()
	if err != nil {
		return err
	}
	target.id, target.root = id, id
	created, updated := r.times(m.now)
	kind := "note"
	if comment {
		target.table, kind = "note_comments", "note_comment"
		parent := m.memos[m.graph.parent[old]]
		target.root = parent.root
		var parentID any
		if parent.table == "note_comments" {
			parentID = parent.id
		}
		err = m.exec(`INSERT INTO note_comments(id,note_id,author_id,parent_comment_id,content_md,created_at_ms,updated_at_ms)
			VALUES (?,?,?,?,?,?,?)`, id, target.root, owner, parentID, content, created, updated)
	} else {
		target.table = "notes"
	}
	if err != nil {
		return err
	}
	payload, err := m.payload("memo", key, "payload", r, target.mapped)
	if err != nil {
		return err
	}
	if comment {
		_, err = m.extension("memo", key, "deferred_feature", target.mapped, map[string]any{
			"visibility": r["visibility"], "row_status": r["row_status"], "pinned": r["pinned"], "uid": r["uid"], "id": old})
	} else {
		err = m.insertNote(key, target, r, payload, created, updated)
	}
	if err != nil {
		return err
	}
	if err := m.archiveJSON("memo", key, target.mapped, payload); err != nil {
		return err
	}
	if err := m.unknownColumns("memo", key, r, target.mapped); err != nil {
		return err
	}
	if err := m.author("memo", key, r.integer("creator_id"), target.mapped); err != nil {
		return err
	}
	hash := shaBytes([]byte(content))
	if err := m.record("memo", key, target.mapped, hash); err != nil {
		return err
	}
	c.ImportedCount++
	m.memos[old] = target
	m.importedNotes[target.mapped] = hash
	if err := m.change(owner, kind, id, 1); err != nil {
		return err
	}
	if comment {
		return m.touchRoot(target.root)
	}
	return nil
}

func (m *importer) insertNote(key string, note memoTarget, r legacyRow, payload map[string]json.RawMessage, created, updated int64) error {
	content := r.text("content")
	parsed := notes.ParseMarkdown(content)
	propertyKey, propertyRaw := lookupRaw(payload, "property")
	property := object(propertyRaw)
	var title string
	if raw := property["title"]; raw != nil && json.Unmarshal(raw, &title) == nil {
		delete(property, "title")
	}
	if title == "" {
		title = parsed.Title
	}
	extractFlag := func(computed bool, names ...string) bool {
		key, raw := lookupRaw(property, names...)
		if raw != nil {
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				delete(property, key)
				if v != computed {
					m.warnings["NOTE_PROPERTY_MISMATCH"]++
				}
				return v
			}
		}
		return computed
	}
	tasks := extractFlag(parsed.HasTasks, "hasTaskList", "has_task_list")
	incomplete := extractFlag(parsed.HasIncompleteTasks, "hasIncompleteTasks", "has_incomplete_tasks")
	code := extractFlag(parsed.HasCode, "hasCode", "has_code")
	links := extractFlag(parsed.HasLinks, "hasLink", "has_link")
	if property != nil {
		if len(property) == 0 {
			delete(payload, propertyKey)
		} else {
			raw, err := json.Marshal(property)
			if err != nil {
				return err
			}
			payload[propertyKey] = raw
		}
	}
	var location any
	if k, v := lookupRaw(payload, "location"); object(v) != nil {
		loc, err := jsonText(cleanValue(v))
		if err != nil {
			return err
		}
		location = loc
		delete(payload, k)
	}
	err := m.exec(`INSERT INTO notes(id,legacy_uid,owner_id,content_md,title,visibility,pinned,archived,has_tasks,has_incomplete_tasks,has_code,
		has_links,location_json,display_time_ms,created_at_ms,updated_at_ms) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		note.id, r.text("uid"), note.owner, content, title, visibility(r.text("visibility")), r.integer("pinned") != 0 || m.graph.pinned[r.integer("id")],
		strings.EqualFold(r.text("row_status"), "ARCHIVED"), tasks, incomplete, code, links, location, created, created, updated)
	if err != nil {
		return err
	}
	return m.recordMemoTags(key, note, memoTags(payload, parsed.Tags), created, false)
}

func memoTags(payload map[string]json.RawMessage, parsed []string) []string {
	var sourceTags []string
	tagKey, raw := lookupRaw(payload, "tags")
	if raw != nil && json.Unmarshal(raw, &sourceTags) == nil {
		delete(payload, tagKey)
	}
	tags := map[string]bool{}
	for _, tag := range append(sourceTags, parsed...) {
		tag = normalizeTag(tag)
		if tag != "" {
			tags[tag] = true
		}
	}
	return sortedKeys(tags)
}

func (m *importer) recordMemoTags(memoKey string, note memoTarget, tags []string, created int64, skipped bool) error {
	for _, tag := range tags {
		counter := m.counter("tags")
		counter.SourceCount++
		if skipped {
			counter.SkippedIdempotentCount++
			continue
		}
		id, _, err := m.ensureTag(note.owner, tag, created)
		if err != nil {
			return err
		}
		if err := m.exec(`INSERT INTO note_tags(note_id,tag_id) VALUES (?,?)`, note.id, id); err != nil {
			return err
		}
		tagKey, err := jsonText([]string{memoKey, tag})
		if err != nil {
			return err
		}
		if err := m.record("memo.tags", tagKey, mapped{"note_tags", note.id + ":" + id}, shaBytes([]byte(tag))); err != nil {
			return err
		}
		counter.ImportedCount++
	}
	return nil
}

func normalizeTag(s string) string {
	return strings.Trim(strings.TrimPrefix(strings.TrimSpace(s), "#"), "/")
}

func (m *importer) ensureTag(owner, name string, created int64) (string, bool, error) {
	var id string
	err := m.conn.QueryRowContext(m.ctx, `SELECT id FROM tags WHERE owner_id=? AND name=?`, owner, name).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	id, err = newID()
	if err != nil {
		return "", false, err
	}
	if err := m.exec(`INSERT INTO tags(id,owner_id,name,created_at_ms) VALUES (?,?,?,?)`, id, owner, name, created); err != nil {
		return "", false, err
	}
	return id, true, m.change(owner, "tag", id, 1)
}

func (m *importer) touchRoot(id string) error {
	// Newly imported notes already carry an UPSERT, which includes relations after commit.
	if _, ok := m.importedNotes[mapped{"notes", id}]; ok {
		return nil
	}
	var owner string
	var rev int64
	if err := m.conn.QueryRowContext(m.ctx, `SELECT owner_id,revision FROM notes WHERE id=?`, id).Scan(&owner, &rev); err != nil {
		return err
	}
	return m.change(owner, "note", id, rev)
}

func (m *importer) importRelation(key string, r legacyRow) (mapped, string, error) {
	source, target := m.memos[r.integer("memo_id")], m.memos[r.integer("related_memo_id")]
	if source.id == "" || target.id == "" || source.id == target.id {
		return mapped{}, "orphan", nil
	}
	switch strings.ToUpper(r.text("type")) {
	case "COMMENT":
		var actual sql.NullString
		var actualRoot string
		if source.table != "note_comments" {
			return mapped{}, "orphan", nil
		}
		if err := m.conn.QueryRowContext(m.ctx, `SELECT note_id,parent_comment_id FROM note_comments WHERE id=?`, source.id).Scan(&actualRoot, &actual); err != nil {
			return mapped{}, "", err
		}
		if (target.table == "notes" && (actual.Valid || actualRoot != target.id)) || (target.table == "note_comments" && actual.String != target.id) {
			return mapped{}, "orphan", nil
		}
		return source.mapped, "", nil
	case "REFERENCE", "EMBED":
		if source.table != "notes" || target.table != "notes" {
			return mapped{}, "orphan", nil
		}
		kind := strings.ToUpper(r.text("type"))
		if err := m.exec(`INSERT INTO note_links(source_note_id,target_note_id,link_type,created_at_ms) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`,
			source.id, target.id, kind, r.millis("created_ts", m.now)); err != nil {
			return mapped{}, "", err
		}
		return mapped{"note_links", source.id + ":" + target.id + ":" + kind}, "", m.touchRoot(source.id)
	default:
		return mapped{}, "orphan", nil
	}
}

func (m *importer) importReaction(key string, r legacyRow) (mapped, string, error) {
	ref := r.text("content_id")
	old, found := m.graph.byUID[strings.TrimPrefix(ref, "memos/")]
	target := m.memos[old]
	if !strings.HasPrefix(ref, "memos/") || !found || target.id == "" || r.text("reaction_type") == "" {
		return mapped{}, "orphan", nil
	}
	kind := "NOTE"
	if target.table == "note_comments" {
		kind = "COMMENT"
	}
	owner := m.owner(r.integer("creator_id"))
	id, err := newID()
	if err != nil {
		return mapped{}, "", err
	}
	emoji := r.text("reaction_type")
	if err := m.exec(`INSERT INTO note_reactions(id,target_type,target_id,user_id,emoji,created_at_ms) VALUES (?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		id, kind, target.id, owner, emoji, r.millis("created_ts", m.now)); err != nil {
		return mapped{}, "", err
	}
	if err := m.conn.QueryRowContext(m.ctx, `SELECT id FROM note_reactions WHERE target_type=? AND target_id=? AND user_id=? AND emoji=?`,
		kind, target.id, owner, emoji).Scan(&id); err != nil {
		return mapped{}, "", err
	}
	result := mapped{"note_reactions", id}
	if err := m.author("reaction", key, r.integer("creator_id"), result); err != nil {
		return mapped{}, "", err
	}
	return result, "", m.touchRoot(target.root)
}

func (m *importer) importShare(key string, r legacyRow) (mapped, string, error) {
	target := m.memos[r.integer("memo_id")]
	if target.table != "notes" {
		return mapped{}, "orphan", nil
	}
	id, err := newID()
	if err != nil {
		return mapped{}, "", err
	}
	token := r.text("uid")
	if token == "" {
		token = id
	}
	var exists bool
	if err := m.conn.QueryRowContext(m.ctx, `SELECT EXISTS(SELECT 1 FROM note_shares WHERE token=?)`, token).Scan(&exists); err != nil {
		return mapped{}, "", err
	}
	enabled := m.opts.SharePolicy == PreserveActiveShares && !exists && r.text("uid") != ""
	var expires, revoked any
	if r["expires_ts"] != nil {
		ms := r.millis("expires_ts", 0)
		expires = ms
		enabled = enabled && ms > m.now
	}
	if exists {
		token = id
		m.warnings["SHARE_TOKEN_COLLISION"]++
	}
	if !enabled {
		revoked = m.now
		m.counter("shares").ImportedDisabled++
	}
	created, updated := r.times(m.now)
	creator := m.owner(r.integer("creator_id"))
	if err := m.exec(`INSERT INTO note_shares(id,token,note_id,creator_id,enabled,expires_at_ms,created_at_ms,updated_at_ms,revoked_at_ms)
		VALUES (?,?,?,?,?,?,?,?,?)`, id, token, target.id, creator, enabled, expires, created, updated, revoked); err != nil {
		return mapped{}, "", err
	}
	result := mapped{"note_shares", id}
	if err := m.author("memo_share", key, r.integer("creator_id"), result); err != nil {
		return mapped{}, "", err
	}
	return result, "", m.change(target.owner, "note_share", id, 1)
}

func (m *importer) importTag(key string, r legacyRow) (mapped, error) {
	author := r.integer("creator_id")
	if r["creator_id"] == nil {
		author = r.integer("user_id")
	}
	name := normalizeTag(r.text("name"))
	if name == "" {
		return m.extension("tag", key, "deferred_feature", mapped{}, archiveRow("tag", r))
	}
	id, _, err := m.ensureTag(m.owner(author), name, r.millis("created_ts", m.now))
	return mapped{"tags", id}, err
}
