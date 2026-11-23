package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type column struct {
	name string
	pk   int
}

type sourceTable struct {
	name    string
	columns []column
}

type schema struct {
	tables                     map[string]sourceTable
	kind, version, fingerprint string
	fingerprintPrefixes        []string
}

type legacyRow map[string]any

func (r legacyRow) text(name string) string {
	switch v := r[name].(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func (r legacyRow) integer(name string) int64 {
	if i, ok := r[name].(int64); ok {
		return i
	}
	i, _ := strconv.ParseInt(r.text(name), 10, 64)
	return i
}

func (r legacyRow) identityKey(table sourceTable) string {
	switch table.name {
	case "memo", "attachment", "resource", "memo_share", "idp":
		if uid := r.text("uid"); uid != "" {
			return uid
		}
		if r["id"] != nil {
			return "id:" + r.text("id")
		}
	}
	var pk []column
	for _, c := range table.columns {
		if c.pk > 0 {
			pk = append(pk, c)
		}
	}
	slices.SortFunc(pk, func(a, b column) int { return a.pk - b.pk })
	if len(pk) == 1 {
		return r.text(pk[0].name)
	}
	var fields []any
	switch table.name {
	case "system_setting":
		return r.text("name")
	case "user_setting":
		fields = []any{r["user_id"], r["key"]}
	case "memo_relation":
		fields = []any{r["memo_id"], r["related_memo_id"], r["type"]}
	case "memo_organizer":
		fields = []any{r["memo_id"], r["user_id"]}
	default:
		for _, c := range pk {
			fields = append(fields, r[c.name])
		}
		if len(fields) == 0 {
			if r["id"] != nil {
				return r.text("id")
			}
			// A row without a stable key is identified by its sanitized contents.
			raw, _ := json.Marshal(archiveRow(table.name, r))
			return "row:" + shaBytes(raw)
		}
	}
	raw, _ := json.Marshal(fields)
	return string(raw)
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func quoteIdentifier(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (table sourceTable) each(ctx context.Context, q queryer, omitBlob bool, visit func(legacyRow, string) error) error {
	if len(table.columns) == 0 {
		return nil
	}
	cols := make([]string, 0, len(table.columns))
	var order []string
	for _, c := range table.columns {
		if omitBlob && c.name == "blob" {
			cols = append(cols, "length("+quoteIdentifier(c.name)+")")
		} else {
			cols = append(cols, quoteIdentifier(c.name))
		}
		if c.pk > 0 {
			order = append(order, quoteIdentifier(c.name))
		}
	}
	if len(order) == 0 {
		for _, c := range table.columns {
			if c.name == "id" {
				order = append(order, quoteIdentifier(c.name))
				break
			}
		}
	}
	if len(order) == 0 {
		order = cols
	}
	rows, err := q.QueryContext(ctx, "SELECT "+strings.Join(cols, ",")+" FROM "+quoteIdentifier(table.name)+" ORDER BY "+strings.Join(order, ","))
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range dest {
		dest[i] = &values[i]
	}
	seen := map[string]int{}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		r := make(legacyRow, len(cols))
		for i, c := range table.columns {
			r[c.name] = values[i]
		}
		key := r.identityKey(table)
		seen[key]++
		if seen[key] > 1 {
			key = "duplicate:" + shaBytes([]byte(key)) + ":" + strconv.Itoa(seen[key])
		}
		if err := visit(r, key); err != nil {
			return err
		}
	}
	return rows.Err()
}

func inspect(ctx context.Context, q queryer, dbSHA string) (*schema, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT GLOB 'sqlite_*' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, name)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	s := &schema{tables: make(map[string]sourceTable), kind: "mymemos"}
	for _, name := range names {
		rows, err := q.QueryContext(ctx, "PRAGMA table_xinfo("+quoteIdentifier(name)+")")
		if err != nil {
			return nil, err
		}
		table := sourceTable{name: name}
		for rows.Next() {
			var c column
			var cid, notnull, hidden int
			var fieldType string
			var defaultValue any
			if err := rows.Scan(&cid, &c.name, &fieldType, &notnull, &defaultValue, &c.pk, &hidden); err != nil {
				rows.Close()
				return nil, err
			}
			// Hidden virtual-table parameters are not stored values.
			if hidden != 1 {
				table.columns = append(table.columns, c)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		s.tables[name] = table
	}
	if err := s.tables["system_setting"].each(ctx, q, false, func(r legacyRow, _ string) error {
		if r.text("name") == "BASIC" {
			var meta map[string]json.RawMessage
			if json.Unmarshal([]byte(r.text("value")), &meta) == nil {
				s.version = strings.TrimPrefix(rawString(meta, "schemaVersion", "schema_version"), "v")
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if !s.has("memo", "id", "content") || !s.has("user", "id", "username") {
		return nil, ErrUnsupportedSchema
	}
	if s.version != "" {
		minor, patch, valid := versionParts(s.version)
		if !valid || minor < 22 || minor > 28 || (minor == 28 && patch > 5) {
			return nil, ErrUnsupportedSchema
		}
		s.version = fmt.Sprintf("0.%d.%d", minor, patch)
	}
	_, resource := s.tables["resource"]
	_, organizer := s.tables["memo_organizer"]
	_, share := s.tables["memo_share"]
	_, identity := s.tables["user_identity"]
	_, theme := s.tables["theme_asset"]
	_, niannian := s.tables["niannian_session"]
	if s.version == "0.28.5" || (theme && niannian) {
		s.kind = "chouchou"
	}
	if s.version == "" {
		switch {
		case s.kind == "chouchou":
			s.version = "0.28.5"
		case identity:
			s.version = "0.28.1"
		case share:
			s.version = "0.27.0"
		case resource && organizer:
			s.version = "0.25.0"
		case resource:
			s.version = "0.22.0"
		case s.has("attachment", "uid"):
			s.version = "0.26.0"
		default:
			return nil, ErrUnsupportedSchema
		}
	}
	if s.has("memo", "uid") {
		var uids []string
		rows, err := q.QueryContext(ctx, `SELECT uid FROM memo WHERE uid IS NOT NULL AND uid <> '' ORDER BY id,uid LIMIT 10`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid string
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return nil, err
			}
			uids = append(uids, uid)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		if len(uids) > 0 {
			var earliest int64
			if s.has("user", "created_ts") {
				if err := q.QueryRowContext(ctx, `SELECT COALESCE(MIN(created_ts),0) FROM "user"`).Scan(&earliest); err != nil {
					return nil, err
				}
			}
			for n := len(uids); n > 0; n-- {
				prefix := slices.Clone(uids[:n])
				slices.Sort(prefix)
				raw, _ := json.Marshal([]any{prefix, earliest, s.version})
				s.fingerprintPrefixes = append(s.fingerprintPrefixes, shaBytes(raw))
			}
			s.fingerprint = s.fingerprintPrefixes[0]
		}
	}
	if s.fingerprint == "" {
		s.fingerprint = dbSHA
	}
	return s, nil
}

func (s *schema) matchPriorFingerprint(ctx context.Context, q queryer) error {
	// A source with fewer than ten notes can grow past its original fingerprint sample.
	for _, fp := range s.fingerprintPrefixes {
		var prior bool
		err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM import_jobs WHERE status='completed' AND source_fingerprint=?)`, fp).Scan(&prior)
		if err != nil {
			return err
		}
		if prior {
			s.fingerprint = fp
			break
		}
	}
	return nil
}

func versionParts(s string) (minor, patch int, valid bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[0] != "0" {
		return 0, 0, false
	}
	minor, e1 := strconv.Atoi(parts[1])
	patch, e2 := strconv.Atoi(parts[2])
	return minor, patch, e1 == nil && e2 == nil && patch >= 0
}

func (s *schema) has(table string, cols ...string) bool {
	columns := s.tables[table].columns
	for _, name := range cols {
		if !slices.ContainsFunc(columns, func(c column) bool { return c.name == name }) {
			return false
		}
	}
	return true
}

type memoIndex struct {
	rows      map[int64]legacyRow
	sequence  []int64
	keys      map[int64]string
	byUID     map[string]int64
	parent    map[int64]int64
	ambiguous map[int64]bool
	pinned    map[int64]bool
}

// buildMemoIndex loads the memo graph before mapping any note.
func buildMemoIndex(ctx context.Context, q queryer, s *schema) (*memoIndex, error) {
	g := &memoIndex{rows: make(map[int64]legacyRow), keys: make(map[int64]string), byUID: make(map[string]int64),
		parent: make(map[int64]int64), ambiguous: make(map[int64]bool), pinned: make(map[int64]bool)}
	if err := s.tables["memo"].each(ctx, q, false, func(r legacyRow, key string) error {
		id := r.integer("id")
		if _, exists := g.rows[id]; exists {
			return ErrUnsupportedSchema
		}
		g.rows[id], g.keys[id] = r, key
		g.sequence = append(g.sequence, id)
		if uid := r.text("uid"); uid != "" {
			g.byUID[uid] = id
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := s.tables["memo_relation"].each(ctx, q, false, func(r legacyRow, _ string) error {
		if strings.EqualFold(r.text("type"), "COMMENT") {
			id, parent := r.integer("memo_id"), r.integer("related_memo_id")
			if other, ok := g.parent[id]; ok && other != parent {
				g.ambiguous[id] = true
			}
			g.parent[id] = parent
		}
		return nil
	}); err != nil {
		return nil, err
	}
	err := s.tables["memo_organizer"].each(ctx, q, false, func(r legacyRow, _ string) error {
		if r.integer("pinned") != 0 {
			g.pinned[r.integer("memo_id")] = true
		}
		return nil
	})
	return g, err
}

// comments returns parent-first order plus cycles, missing parents, and descendants of invalid comments.
func (g *memoIndex) comments() ([]int64, map[int64]bool) {
	var ordered []int64
	bad := make(map[int64]bool)
	seen := make(map[int64]bool)
	for _, id := range g.sequence {
		if _, ok := g.parent[id]; !ok || seen[id] {
			continue
		}
		var chain []int64
		current := id
		valid := true
		for {
			if g.rows[current] == nil || g.ambiguous[current] {
				valid = false
				break
			}
			parent, comment := g.parent[current]
			if !comment {
				break
			}
			if seen[current] {
				valid = !bad[current]
				break
			}
			seen[current], bad[current] = true, true
			chain = append(chain, current)
			current = parent
		}
		for i := len(chain) - 1; i >= 0; i-- {
			bad[chain[i]] = !valid
			if valid {
				ordered = append(ordered, chain[i])
			}
		}
		if g.ambiguous[id] {
			bad[id], seen[id] = true, true
		}
	}
	return ordered, bad
}

func (s *Service) preflight(ctx context.Context, q queryer, sc *schema, info snapshotInfo) (*Preflight, error) {
	p := &Preflight{Source: info.sourceReport(sc.kind, sc.version), TableCounts: make(map[string]int),
		UnknownColumns: make(map[string][]string), Warnings: []Warning{}, Users: []LegacyUser{}, UnknownTables: []string{}}
	p.WalMissingWarning = info.WalMode && info.Before[FileWAL] == ""
	if p.WalMissingWarning {
		p.Warnings = append(p.Warnings, newWarning(WarningWALMissing, 1))
	}
	for _, name := range sortedKeys(sc.tables) {
		var count int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdentifier(name)).Scan(&count); err != nil {
			return p, err
		}
		p.TableCounts[name] = count
		known := knownColumns[name]
		if known == "" {
			p.UnknownTables = append(p.UnknownTables, name)
			continue
		}
		for _, c := range sc.tables[name].columns {
			if !hasColumn(known, c.name) {
				p.UnknownColumns[name] = append(p.UnknownColumns[name], c.name)
			}
		}
	}
	err := sc.tables["user"].each(ctx, q, false, func(r legacyRow, _ string) error {
		p.Users = append(p.Users, LegacyUser{r.integer("id"), r.text("username"), r.text("nickname"), legacyRole(r.text("role"))})
		return nil
	})
	if err != nil {
		return p, err
	}
	graph, err := buildMemoIndex(ctx, q, sc)
	if err != nil {
		return p, err
	}
	_, invalid := graph.comments()
	for _, bad := range invalid {
		if bad {
			p.OrphanCount++
		}
	}
	for _, name := range []string{"memo_relation", "reaction", "memo_share", "attachment", "resource"} {
		if err := sc.tables[name].each(ctx, q, true, func(r legacyRow, _ string) error {
			id, other := r.integer("memo_id"), r.integer("related_memo_id")
			switch name {
			case "memo_relation":
				if graph.rows[id] == nil || graph.rows[other] == nil || invalid[id] || invalid[other] || id == other {
					p.OrphanCount++
				} else if strings.EqualFold(r.text("type"), "REFERENCE") {
					_, sourceComment := graph.parent[id]
					_, targetComment := graph.parent[other]
					if sourceComment || targetComment {
						p.OrphanCount++
					}
				}
			case "reaction":
				ref := r.text("content_id")
				target, ok := graph.byUID[strings.TrimPrefix(ref, "memos/")]
				if !strings.HasPrefix(ref, "memos/") || !ok || invalid[target] {
					p.OrphanCount++
				}
			case "memo_share":
				_, comment := graph.parent[id]
				if graph.rows[id] == nil || comment {
					p.OrphanCount++
				}
			default:
				if r["memo_id"] != nil && graph.rows[id] == nil {
					p.OrphanCount++
				}
				switch storageType(r) {
				case "LOCAL":
					f, err := openAsset(info.AssetsDir, attachmentReference(r))
					if err != nil {
						p.MissingAttachmentCount++
						return nil
					}
					stat, err := f.Stat()
					_ = f.Close()
					if err != nil {
						return err
					}
					if stat.Size() == 0 && r.integer("size") > 0 {
						p.MissingAttachmentCount++
					}
				case "DATABASE":
					if r["blob"] == nil {
						p.MissingAttachmentCount++
					}
				}
			}
			return nil
		}); err != nil {
			return p, err
		}
	}
	if p.MissingAttachmentCount > 0 {
		p.Warnings = append(p.Warnings, newWarning("MISSING_ATTACHMENT_BLOB", p.MissingAttachmentCount))
	}
	err = s.store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM import_entity_map WHERE source_fingerprint=?`, sc.fingerprint).Scan(&p.ExistingEntityCount)
	return p, err
}

func isMissingAsset(err error) bool { return errors.Is(err, os.ErrNotExist) }
