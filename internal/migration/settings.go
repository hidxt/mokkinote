package migration

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

type userPlan struct {
	id     string
	row    legacyRow
	create bool
}

func planUsers(ctx context.Context, target queryer, legacy *sql.DB, sc *schema, job *Job, opts ExecuteOptions) (map[int64]userPlan, error) {
	users := make(map[int64]userPlan)
	explicit := make(map[int64]UserMapping)
	for _, u := range opts.UserMappings {
		explicit[u.LegacyUserID] = u
	}
	err := sc.tables["user"].each(ctx, legacy, false, func(r legacyRow, key string) error {
		id := r.integer("id")
		if _, exists := users[id]; exists {
			return ErrUnsupportedSchema
		}
		mapping, hasMapping := explicit[id]
		delete(explicit, id)
		existing, err := lookupMap(ctx, target, sc.fingerprint, "user", key)
		if err != nil {
			return err
		}
		plan := userPlan{id: job.InitiatedBy, row: r}
		if hasMapping && mapping.TargetUserID != "" {
			plan.id = mapping.TargetUserID
		}
		// Credentials never enter the import plan or extension archive.
		delete(r, "password_hash")
		if existing.id != "" {
			var exists bool
			if err := target.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=?)`, existing.id).Scan(&exists); err != nil {
				return err
			}
			if exists {
				plan.id = existing.id
			}
		} else if (hasMapping && mapping.TargetMode == CreateLockedUsers) || (!hasMapping && opts.AccountMapping == CreateLockedUsers) {
			plan.id, err = newID()
			if err != nil {
				return err
			}
			plan.create = true
		}
		users[id] = plan
		return nil
	})
	if err == nil && len(explicit) > 0 {
		err = ErrInvalidRequest
	}
	return users, err
}

func (m *importer) importUser(key string, r legacyRow) (mapped, error) {
	plan := m.users[r.integer("id")]
	if !plan.create && plan.id != m.job.InitiatedBy {
		if err := requireAdmin(m.ctx, m.conn, plan.id); err != nil {
			return mapped{}, err
		}
	}
	result := mapped{"users", plan.id}
	raw := archiveRow("user", r)
	if r["password_hash"] != nil {
		m.report.SecurityActions.LegacyPasswordsDiscarded = true
	}
	raw["role"] = legacyRole(r.text("role"))
	if plan.create {
		name := strings.TrimSpace(r.text("username"))
		if name == "" {
			name = "legacy-user"
		}
		var exists bool
		if err := m.conn.QueryRowContext(m.ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=?)`, name).Scan(&exists); err != nil {
			return mapped{}, err
		}
		if exists {
			base := name + "-legacy-" + r.text("id")
			name = base
			for i := 2; ; i++ {
				if err := m.conn.QueryRowContext(m.ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=?)`, name).Scan(&exists); err != nil {
					return mapped{}, err
				}
				if !exists {
					break
				}
				name = base + "-" + strconv.Itoa(i)
			}
		}
		created, updated := r.times(m.now)
		mime, avatar := avatarData(r.text("avatar_url"))
		if err := m.exec(`INSERT INTO users(id,username,role,status,display_name,email,bio,avatar_mime,avatar_blob,password_hash,
			password_algo,created_at_ms,updated_at_ms) VALUES (?,?,'USER','LOCKED',?,?,?,?,?,'!','locked',?,?)`,
			plan.id, name, r.text("nickname"), r.text("email"), r.text("description"), mime, avatar, created, updated); err != nil {
			return mapped{}, err
		}
		if mime != "" {
			delete(raw, "avatar_url")
		}
	}
	_, err := m.extension("user", key, "deferred_feature", result, raw)
	return result, err
}

func avatarData(raw string) (string, []byte) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil
	}
	header, data, ok := strings.Cut(raw[5:], ",")
	if !ok || !strings.HasSuffix(header, ";base64") {
		return "", nil
	}
	mime := strings.TrimSuffix(header, ";base64")
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", nil
	}
	avatar, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(avatar) == 0 {
		return "", nil
	}
	return mime, avatar
}

func rawArray(raw json.RawMessage) []json.RawMessage {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}

func (m *importer) countSkippedDerived(table string, r legacyRow) error {
	obj := object(json.RawMessage(r.text("value")))
	var name string
	var num int
	switch {
	case table == "user_setting" && r.text("key") == "SHORTCUTS":
		name = "savedFilters"
		num = len(rawArray(take(obj, "shortcuts")))
	case table == "system_setting" && r.text("name") == "TAGS":
		name = "tagStyles"
		num = len(object(take(obj, "tags")))
	default:
		return nil
	}
	c := m.counter(name)
	c.SourceCount += num
	c.SkippedIdempotentCount += num
	return nil
}

func (m *importer) importUserSetting(key string, r legacyRow) (mapped, error) {
	owner := m.owner(r.integer("user_id"))
	target := mapped{"users", owner}
	obj, err := m.payload("user_setting", key, "value", r, target)
	if err != nil {
		return mapped{}, err
	}
	switch strings.ToUpper(r.text("key")) {
	case "GENERAL":
		locale := rawString(obj, "locale")
		if locale == "en" || locale == "zh-Hans" {
			delete(obj, "locale")
		} else {
			locale = "zh-Hans"
		}
		theme := rawString(obj, "theme")
		switch theme {
		case "mokki", "ocean", "forest", "sakura", "sunset", "lavender", "midnight":
			delete(obj, "theme")
		default:
			theme = "mokki"
		}
		visKey, visRaw := lookupRaw(obj, "memoVisibility", "memo_visibility")
		vis := visibility(asString(visRaw))
		if strings.EqualFold(vis, asString(visRaw)) {
			delete(obj, visKey)
		}
		result, err := m.conn.ExecContext(m.ctx, `INSERT INTO user_preferences(user_id,locale,palette,default_visibility,updated_at_ms)
			VALUES (?,?,?,?,?) ON CONFLICT DO NOTHING`, owner, locale, theme, vis, m.now)
		if err != nil {
			return mapped{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return mapped{}, err
		}
		if n == 1 {
			target = mapped{"user_preferences", owner}
			if err := m.change(owner, "user_preference", owner, 1); err != nil {
				return mapped{}, err
			}
		} else {
			// Existing preferences remain authoritative.
			obj = object(json.RawMessage(r.text("value")))
		}
	case "SHORTCUTS":
		raw := obj["shortcuts"]
		if list := rawArray(raw); list != nil {
			delete(obj, "shortcuts")
			for i, item := range list {
				if err := m.importShortcut(key, owner, i, item); err != nil {
					return mapped{}, err
				}
			}
		}
	default:
		return m.archiveDeferred("user_setting", key, r)
	}
	if err := m.archiveJSON("user_setting", key, target, obj); err != nil {
		return mapped{}, err
	}
	return target, nil
}

func (m *importer) importShortcut(key, owner string, index int, raw json.RawMessage) error {
	c := m.counter("savedFilters")
	c.SourceCount++
	obj := object(raw)
	sourceKey := key + ":" + strconv.Itoa(index)
	if obj == nil {
		result, err := m.extension("user_setting.shortcuts", sourceKey, "quarantined_orphan", mapped{}, cleanValue(raw))
		if err != nil {
			return err
		}
		c.QuarantinedOrphanCount++
		return m.record("user_setting.shortcuts", sourceKey, result, contentDigest(cleanValue(raw)))
	}
	id, err := newID()
	if err != nil {
		return err
	}
	title, expr := asString(take(obj, "title")), asString(take(obj, "filter"))
	if err := m.exec(`INSERT INTO saved_filters(id,owner_id,title,filter_expr,sort_order,created_at_ms,updated_at_ms)
		VALUES (?,?,?,?,?,?,?)`, id, owner, title, expr, index, m.now, m.now); err != nil {
		return err
	}
	target := mapped{"saved_filters", id}
	if err := m.archiveJSON("user_setting.shortcuts", sourceKey, target, obj); err != nil {
		return err
	}
	if err := m.record("user_setting.shortcuts", sourceKey, target, contentDigest(cleanValue(raw))); err != nil {
		return err
	}
	c.ImportedCount++
	return m.change(owner, "saved_filter", id, 1)
}

func (m *importer) importSystemSetting(key string, r legacyRow) (mapped, error) {
	obj, err := m.payload("system_setting", key, "value", r, mapped{})
	if err != nil {
		return mapped{}, err
	}
	target := mapped{}
	switch strings.ToUpper(r.text("name")) {
	case "BASIC":
		take(obj, "schemaVersion", "schema_version")
	case "TAGS":
		if tags := object(obj["tags"]); tags != nil {
			for _, pattern := range sortedKeys(tags) {
				if err := m.importTagStyle(key, pattern, tags[pattern]); err != nil {
					return mapped{}, err
				}
			}
			delete(obj, "tags")
		}
	case "GENERAL":
		for name := range obj {
			if normalizeKey(name) == "additionalscript" {
				delete(obj, name)
				m.report.SecurityActions.LegacyAdditionalScriptRemoved = true
			}
		}
		// Branding and registration policy are archived for administrator review.
	case "MEMO_RELATED":
		policy := map[string]any{}
		consumed := []string{}
		if name, v := lookupRaw(obj, "contentLengthLimit", "content_length_limit"); name != "" {
			var n int
			if json.Unmarshal(v, &n) == nil && n > 0 {
				policy["max_content_bytes"] = n
				consumed = append(consumed, name)
			}
		}
		if v := obj["reactions"]; v != nil {
			var reactions []string
			if json.Unmarshal(v, &reactions) == nil && reactions != nil {
				policy["reactions"] = reactions
				consumed = append(consumed, "reactions")
			}
		}
		if len(policy) > 0 {
			raw, err := jsonText(policy)
			if err != nil {
				return mapped{}, err
			}
			res, err := m.conn.ExecContext(m.ctx, `INSERT INTO instance_settings(key,value_json,updated_by,updated_at_ms)
				VALUES ('note_policy',?,?,?) ON CONFLICT DO NOTHING`, raw, m.job.InitiatedBy, m.now)
			if err != nil {
				return mapped{}, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return mapped{}, err
			}
			if n == 1 {
				target = mapped{"instance_settings", "note_policy"}
				for _, name := range consumed {
					delete(obj, name)
				}
				if err := m.change(m.job.InitiatedBy, "user_preference", "instance_settings", 1); err != nil {
					return mapped{}, err
				}
			}
		}
	case "STORAGE", "NOTIFICATION", "AI":
		m.report.SecurityActions.RedactedExternalSecrets = append(m.report.SecurityActions.RedactedExternalSecrets, strings.ToUpper(r.text("name")))
	default:
		return m.archiveDeferred("system_setting", key, r)
	}
	raw := map[string]any{"description": cleanValue(r["description"])}
	for k, v := range obj {
		if !secretName(k) {
			raw[k] = cleanValue(v)
		}
	}
	return m.extension("system_setting", key, "unknown_json_keys", target, raw)
}

func (m *importer) importTagStyle(key, pattern string, raw json.RawMessage) error {
	c := m.counter("tagStyles")
	c.SourceCount++
	obj := object(raw)
	sourceKey := key + ":" + pattern
	if obj == nil {
		result, err := m.extension("system_setting.tags", sourceKey, "quarantined_orphan", mapped{}, cleanValue(raw))
		if err != nil {
			return err
		}
		c.QuarantinedOrphanCount++
		return m.record("system_setting.tags", sourceKey, result, contentDigest(cleanValue(raw)))
	}
	id, err := newID()
	if err != nil {
		return err
	}
	owner := m.job.InitiatedBy
	var existing string
	err = m.conn.QueryRowContext(m.ctx, `SELECT id FROM tag_styles WHERE owner_id=? AND pattern=?`, owner, pattern).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		bg := asString(take(obj, "backgroundColor", "background_color"))
		blur := asBool(take(obj, "blurContent", "blur_content"))
		if err := m.exec(`INSERT INTO tag_styles(id,owner_id,pattern,is_regex,bg_color,blur_content,created_at_ms,updated_at_ms)
			VALUES (?,?,?,1,?,?,?,?)`, id, owner, pattern, bg, blur, m.now, m.now); err != nil {
			return err
		}
		if err := m.change(owner, "tag_style", id, 1); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		id = existing
	}
	result := mapped{"tag_styles", id}
	if err := m.archiveJSON("system_setting.tags", sourceKey, result, obj); err != nil {
		return err
	}
	c.ImportedCount++
	return m.record("system_setting.tags", sourceKey, result, contentDigest(cleanValue(raw)))
}

func (m *importer) archiveDeferred(table, key string, r legacyRow) (mapped, error) {
	raw := archiveRow(table, r)
	switch table {
	case "idp":
		if obj := object(json.RawMessage(r.text("config"))); obj == nil && r.text("config") != "" {
			raw["config"] = "[redacted]"
		}
	case "inbox":
		raw["target_sender_id"] = m.owner(r.integer("sender_id"))
		raw["target_receiver_id"] = m.owner(r.integer("receiver_id"))
		var message any
		dec := json.NewDecoder(strings.NewReader(r.text("message")))
		dec.UseNumber()
		if json.Valid([]byte(r.text("message"))) && dec.Decode(&message) == nil {
			raw["message"] = cleanValue(message)
			raw["mapped_message"] = m.mapInboxMessage(cleanValue(message))
		}
	case "system_setting", "user_setting":
		v := r.text("value")
		if v != "" && !json.Valid([]byte(v)) {
			raw["value"] = "[redacted]"
		}
	}
	return m.extension(table, key, "deferred_feature", mapped{}, raw)
}

func (m *importer) mapInboxMessage(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			switch normalizeKey(k) {
			case "memoid", "relatedmemoid":
				old, _ := strconv.ParseInt(legacyRow{"id": item}.text("id"), 10, 64)
				if target := m.memos[old]; target.id != "" {
					x[k] = target.id
				}
			default:
				x[k] = m.mapInboxMessage(item)
			}
		}
	case []any:
		for i, item := range x {
			x[i] = m.mapInboxMessage(item)
		}
	}
	return v
}
