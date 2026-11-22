-- MokkiNote initial schema baseline (v1.0 Cross-Reviewed)
-- Note: Executed by the Go migration runner inside an outer BEGIN IMMEDIATE transaction.
-- Contains 29 relational tables + 1 FTS5 virtual table (notes_fts) + FTS5 sync triggers.

-- ============================================================================
-- 1. Instance Bootstrap, Migrations & System Settings
-- ============================================================================

CREATE TABLE IF NOT EXISTS schema_migrations (
  version         INTEGER PRIMARY KEY,
  name            TEXT    NOT NULL,
  checksum_sha256 TEXT    NOT NULL,
  applied_at_ms   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS instance_bootstrap (
  singleton               INTEGER PRIMARY KEY CHECK (singleton = 1),
  initialized             INTEGER NOT NULL CHECK (initialized IN (0, 1)) DEFAULT 0,
  setup_token_hash        TEXT    NOT NULL DEFAULT '',
  setup_token_expires_ms  INTEGER NOT NULL DEFAULT 0,
  recovery_key_confirmed  INTEGER NOT NULL CHECK (recovery_key_confirmed IN (0, 1)) DEFAULT 0,
  initialized_by_user_id  TEXT    DEFAULT NULL,
  initialized_at_ms       INTEGER DEFAULT NULL
);

CREATE TABLE IF NOT EXISTS instance_settings (
  key           TEXT    PRIMARY KEY,
  value_json    TEXT    NOT NULL,
  updated_by    TEXT    DEFAULT NULL,
  updated_at_ms INTEGER NOT NULL
);

-- ============================================================================
-- 2. Users, Authentication, Sessions, 2FA & Preferences
-- ============================================================================

CREATE TABLE IF NOT EXISTS users (
  id             TEXT    PRIMARY KEY,
  username       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
  role           TEXT    NOT NULL CHECK (role IN ('ADMIN', 'USER')) DEFAULT 'USER',
  status         TEXT    NOT NULL CHECK (status IN ('ACTIVE', 'LOCKED', 'ARCHIVED')) DEFAULT 'ACTIVE',
  display_name   TEXT    NOT NULL DEFAULT '',
  email          TEXT    NOT NULL DEFAULT '',
  bio            TEXT    NOT NULL DEFAULT '',
  avatar_mime    TEXT    NOT NULL DEFAULT '',
  avatar_blob    BLOB    DEFAULT NULL,
  password_hash  TEXT    NOT NULL,
  password_algo  TEXT    NOT NULL CHECK (password_algo IN ('argon2id', 'locked')) DEFAULT 'argon2id',
  token_version  INTEGER NOT NULL DEFAULT 1,
  created_at_ms  INTEGER NOT NULL,
  updated_at_ms  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  id                  TEXT    PRIMARY KEY,
  user_id             TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  refresh_token_hash  TEXT    NOT NULL UNIQUE,
  device_name         TEXT    NOT NULL DEFAULT '',
  client_type         TEXT    NOT NULL CHECK (client_type IN ('web', 'pwa', 'windows', 'macos', 'android', 'ios', 'cli')) DEFAULT 'web',
  user_agent          TEXT    NOT NULL DEFAULT '',
  ip_address          TEXT    NOT NULL DEFAULT '',
  created_at_ms       INTEGER NOT NULL,
  last_seen_at_ms     INTEGER NOT NULL,
  expires_at_ms       INTEGER NOT NULL,
  revoked_at_ms       INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_active ON sessions(user_id, revoked_at_ms, expires_at_ms);

CREATE TABLE IF NOT EXISTS personal_access_tokens (
  id            TEXT    PRIMARY KEY,
  user_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name          TEXT    NOT NULL,
  token_prefix  TEXT    NOT NULL,
  token_hash    TEXT    NOT NULL UNIQUE,
  scopes_json   TEXT    NOT NULL DEFAULT '["*"]',
  last_used_ms  INTEGER DEFAULT NULL,
  expires_at_ms INTEGER DEFAULT NULL,
  revoked_at_ms INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_pat_user ON personal_access_tokens(user_id, revoked_at_ms);

CREATE TABLE IF NOT EXISTS user_totp (
  user_id                TEXT    PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  enabled                INTEGER NOT NULL CHECK (enabled IN (0, 1)) DEFAULT 0,
  key_version            INTEGER NOT NULL DEFAULT 1,
  secret_nonce           BLOB    NOT NULL,
  secret_ciphertext      BLOB    NOT NULL,
  last_used_step         INTEGER NOT NULL DEFAULT 0,
  pending_challenge_hash TEXT    DEFAULT NULL,
  enrolled_at_ms         INTEGER DEFAULT NULL,
  updated_at_ms          INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS user_recovery_codes (
  id            TEXT    PRIMARY KEY,
  user_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash     TEXT    NOT NULL,
  used_at_ms    INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL,
  UNIQUE (user_id, code_hash)
);
CREATE INDEX IF NOT EXISTS idx_recovery_codes_user_unused ON user_recovery_codes(user_id, used_at_ms);

CREATE TABLE IF NOT EXISTS auth_rate_limits (
  scope_key        TEXT    PRIMARY KEY,
  failed_count     INTEGER NOT NULL DEFAULT 0,
  window_start_ms  INTEGER NOT NULL,
  locked_until_ms  INTEGER NOT NULL DEFAULT 0,
  updated_at_ms    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_auth_rate_limits_lock ON auth_rate_limits(locked_until_ms);

CREATE TABLE IF NOT EXISTS user_preferences (
  user_id            TEXT    PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  locale             TEXT    NOT NULL DEFAULT 'zh-Hans',
  appearance         TEXT    NOT NULL CHECK (appearance IN ('system', 'light', 'dark')) DEFAULT 'system',
  material           TEXT    NOT NULL CHECK (material IN ('glass', 'solid')) DEFAULT 'glass',
  palette            TEXT    NOT NULL CHECK (palette IN ('mokki', 'ocean', 'forest', 'sakura', 'sunset', 'lavender', 'midnight')) DEFAULT 'mokki',
  default_visibility TEXT    NOT NULL CHECK (default_visibility IN ('PRIVATE', 'PROTECTED', 'PUBLIC')) DEFAULT 'PRIVATE',
  week_start_day     INTEGER NOT NULL CHECK (week_start_day BETWEEN 0 AND 6) DEFAULT 1,
  editor_mode        TEXT    NOT NULL CHECK (editor_mode IN ('split', 'source', 'preview')) DEFAULT 'split',
  extra_json         TEXT    NOT NULL DEFAULT '{}',
  revision           INTEGER NOT NULL DEFAULT 1,
  updated_at_ms      INTEGER NOT NULL
);

-- ============================================================================
-- 3. Notes, FTS5, Comments, Links, Tags, Reactions, Shares & Saved Filters
-- ============================================================================

CREATE TABLE IF NOT EXISTS notes (
  id                   TEXT    PRIMARY KEY,
  legacy_uid           TEXT    DEFAULT NULL,
  owner_id             TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  content_md           TEXT    NOT NULL DEFAULT '',
  title                TEXT    NOT NULL DEFAULT '',
  visibility           TEXT    NOT NULL CHECK (visibility IN ('PRIVATE', 'PROTECTED', 'PUBLIC')) DEFAULT 'PRIVATE',
  pinned               INTEGER NOT NULL CHECK (pinned IN (0, 1)) DEFAULT 0,
  archived             INTEGER NOT NULL CHECK (archived IN (0, 1)) DEFAULT 0,
  has_tasks            INTEGER NOT NULL CHECK (has_tasks IN (0, 1)) DEFAULT 0,
  has_incomplete_tasks INTEGER NOT NULL CHECK (has_incomplete_tasks IN (0, 1)) DEFAULT 0,
  has_code             INTEGER NOT NULL CHECK (has_code IN (0, 1)) DEFAULT 0,
  has_links            INTEGER NOT NULL CHECK (has_links IN (0, 1)) DEFAULT 0,
  location_json        TEXT    DEFAULT NULL,
  revision             INTEGER NOT NULL DEFAULT 1,
  display_time_ms      INTEGER NOT NULL,
  created_at_ms        INTEGER NOT NULL,
  updated_at_ms        INTEGER NOT NULL,
  deleted_at_ms        INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_notes_feed ON notes(owner_id, deleted_at_ms, archived, pinned DESC, display_time_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_notes_updated ON notes(owner_id, deleted_at_ms, updated_at_ms DESC);
CREATE INDEX IF NOT EXISTS idx_notes_visibility ON notes(visibility, deleted_at_ms, archived, display_time_ms DESC);
CREATE INDEX IF NOT EXISTS idx_notes_legacy_uid ON notes(owner_id, legacy_uid) WHERE legacy_uid IS NOT NULL;

CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
  note_id UNINDEXED,
  title,
  content_md,
  tokenize = 'unicode61'
);

CREATE TRIGGER IF NOT EXISTS trg_notes_fts_insert
AFTER INSERT ON notes
WHEN new.deleted_at_ms IS NULL
BEGIN
  INSERT INTO notes_fts(note_id, title, content_md)
  VALUES (new.id, new.title, new.content_md);
END;

CREATE TRIGGER IF NOT EXISTS trg_notes_fts_update
AFTER UPDATE OF title, content_md, deleted_at_ms ON notes
BEGIN
  DELETE FROM notes_fts WHERE note_id = old.id;
  INSERT INTO notes_fts(note_id, title, content_md)
  SELECT new.id, new.title, new.content_md
  WHERE new.deleted_at_ms IS NULL;
END;

CREATE TRIGGER IF NOT EXISTS trg_notes_fts_delete
AFTER DELETE ON notes
BEGIN
  DELETE FROM notes_fts WHERE note_id = old.id;
END;

CREATE TABLE IF NOT EXISTS note_comments (
  id                TEXT    PRIMARY KEY,
  note_id           TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  author_id         TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  parent_comment_id TEXT    DEFAULT NULL REFERENCES note_comments(id) ON DELETE SET NULL,
  content_md        TEXT    NOT NULL,
  revision          INTEGER NOT NULL DEFAULT 1,
  created_at_ms     INTEGER NOT NULL,
  updated_at_ms     INTEGER NOT NULL,
  deleted_at_ms     INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_note_comments_note ON note_comments(note_id, deleted_at_ms, created_at_ms ASC);

CREATE TABLE IF NOT EXISTS note_links (
  source_note_id TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  target_note_id TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  link_type      TEXT    NOT NULL CHECK (link_type IN ('REFERENCE', 'EMBED')) DEFAULT 'REFERENCE',
  created_at_ms  INTEGER NOT NULL,
  PRIMARY KEY (source_note_id, target_note_id, link_type),
  CHECK (source_note_id <> target_note_id)
);
CREATE INDEX IF NOT EXISTS idx_note_links_target ON note_links(target_note_id);

CREATE TABLE IF NOT EXISTS tags (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name          TEXT    NOT NULL,
  created_at_ms INTEGER NOT NULL,
  UNIQUE (owner_id, name)
);
CREATE INDEX IF NOT EXISTS idx_tags_owner_name ON tags(owner_id, name);

CREATE TABLE IF NOT EXISTS note_tags (
  note_id TEXT NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  tag_id  TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
  PRIMARY KEY (note_id, tag_id)
);
CREATE INDEX IF NOT EXISTS idx_note_tags_tag ON note_tags(tag_id);

CREATE TABLE IF NOT EXISTS tag_styles (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pattern       TEXT    NOT NULL,
  is_regex      INTEGER NOT NULL CHECK (is_regex IN (0, 1)) DEFAULT 0,
  bg_color      TEXT    NOT NULL DEFAULT '',
  blur_content  INTEGER NOT NULL CHECK (blur_content IN (0, 1)) DEFAULT 0,
  revision      INTEGER NOT NULL DEFAULT 1,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL,
  UNIQUE (owner_id, pattern)
);

CREATE TABLE IF NOT EXISTS note_reactions (
  id            TEXT    PRIMARY KEY,
  target_type   TEXT    NOT NULL CHECK (target_type IN ('NOTE', 'COMMENT')) DEFAULT 'NOTE',
  target_id     TEXT    NOT NULL,
  user_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  emoji         TEXT    NOT NULL,
  created_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL,
  UNIQUE (target_type, target_id, user_id, emoji)
);
CREATE INDEX IF NOT EXISTS idx_note_reactions_target ON note_reactions(target_type, target_id, deleted_at_ms);

CREATE TABLE IF NOT EXISTS note_shares (
  id            TEXT    PRIMARY KEY,
  token         TEXT    NOT NULL UNIQUE,
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  creator_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  enabled       INTEGER NOT NULL CHECK (enabled IN (0, 1)) DEFAULT 1,
  expires_at_ms INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  revoked_at_ms INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_note_shares_note ON note_shares(note_id, enabled, revoked_at_ms);

CREATE TABLE IF NOT EXISTS saved_filters (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title         TEXT    NOT NULL,
  filter_expr   TEXT    NOT NULL,
  sort_order    INTEGER NOT NULL DEFAULT 0,
  revision      INTEGER NOT NULL DEFAULT 1,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_saved_filters_owner ON saved_filters(owner_id, deleted_at_ms, sort_order);

-- ============================================================================
-- 4. Attachments & Optional At-Rest Encryption Jobs
-- ============================================================================

CREATE TABLE IF NOT EXISTS attachments (
  id                 TEXT    PRIMARY KEY,
  legacy_uid         TEXT    DEFAULT NULL,
  owner_id           TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  filename           TEXT    NOT NULL,
  mime_type          TEXT    NOT NULL,
  plain_size_bytes   INTEGER NOT NULL CHECK (plain_size_bytes >= 0),
  plain_sha256       TEXT    NOT NULL,
  storage_backend    TEXT    NOT NULL CHECK (storage_backend IN ('LOCAL', 'S3', 'EXTERNAL')) DEFAULT 'LOCAL',
  storage_path       TEXT    NOT NULL DEFAULT '',
  blob_status        TEXT    NOT NULL CHECK (blob_status IN ('ready', 'missing_blob', 'external')) DEFAULT 'ready',
  encryption_state   TEXT    NOT NULL CHECK (encryption_state IN ('plain', 'encrypting', 'encrypted', 'decrypting')) DEFAULT 'plain',
  key_version        INTEGER NOT NULL DEFAULT 0,
  nonce_prefix       BLOB    DEFAULT NULL,
  chunk_size_bytes   INTEGER NOT NULL DEFAULT 65536,
  enc_size_bytes     INTEGER DEFAULT NULL,
  motion_meta_json   TEXT    DEFAULT NULL,
  external_meta_json TEXT    DEFAULT NULL,
  revision           INTEGER NOT NULL DEFAULT 1,
  created_at_ms      INTEGER NOT NULL,
  updated_at_ms      INTEGER NOT NULL,
  deleted_at_ms      INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_owner ON attachments(owner_id, deleted_at_ms, created_at_ms DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_enc_state ON attachments(encryption_state) WHERE encryption_state IN ('encrypting', 'decrypting');
CREATE INDEX IF NOT EXISTS idx_attachments_blob_status ON attachments(owner_id, blob_status, deleted_at_ms);
CREATE INDEX IF NOT EXISTS idx_attachments_legacy_uid ON attachments(owner_id, legacy_uid) WHERE legacy_uid IS NOT NULL;

CREATE TABLE IF NOT EXISTS note_attachments (
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  attachment_id TEXT    NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
  sort_order    INTEGER NOT NULL DEFAULT 0,
  created_at_ms INTEGER NOT NULL,
  PRIMARY KEY (note_id, attachment_id)
);
CREATE INDEX IF NOT EXISTS idx_note_attachments_att ON note_attachments(attachment_id);

CREATE TABLE IF NOT EXISTS attachment_encryption_jobs (
  id              TEXT    PRIMARY KEY,
  target_state    TEXT    NOT NULL CHECK (target_state IN ('encrypted', 'plain')),
  target_key_ver  INTEGER NOT NULL,
  status          TEXT    NOT NULL CHECK (status IN ('running', 'paused', 'completed', 'failed')) DEFAULT 'running',
  total_files     INTEGER NOT NULL DEFAULT 0,
  processed_files INTEGER NOT NULL DEFAULT 0,
  failed_files    INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT    NOT NULL DEFAULT '',
  started_by      TEXT    NOT NULL REFERENCES users(id),
  started_at_ms   INTEGER NOT NULL,
  updated_at_ms   INTEGER NOT NULL,
  finished_at_ms  INTEGER DEFAULT NULL
);

-- ============================================================================
-- 5. Traditional Hierarchical Mindmaps
-- ============================================================================

CREATE TABLE IF NOT EXISTS mindmaps (
  id             TEXT    PRIMARY KEY,
  owner_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  title          TEXT    NOT NULL DEFAULT '未命名思维导图',
  schema_version INTEGER NOT NULL DEFAULT 1,
  layout_mode    TEXT    NOT NULL CHECK (layout_mode IN ('mindmap_balanced', 'logic_right', 'logic_left', 'org_down')) DEFAULT 'mindmap_balanced',
  tree_json      TEXT    NOT NULL CHECK (length(CAST(tree_json AS BLOB)) <= 2097152),
  node_count     INTEGER NOT NULL CHECK (node_count BETWEEN 1 AND 2000) DEFAULT 1,
  search_text    TEXT    NOT NULL DEFAULT '',
  archived       INTEGER NOT NULL CHECK (archived IN (0, 1)) DEFAULT 0,
  pinned         INTEGER NOT NULL CHECK (pinned IN (0, 1)) DEFAULT 0,
  revision       INTEGER NOT NULL DEFAULT 1,
  created_at_ms  INTEGER NOT NULL,
  updated_at_ms  INTEGER NOT NULL,
  deleted_at_ms  INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_mindmaps_owner ON mindmaps(owner_id, deleted_at_ms, archived, pinned DESC, updated_at_ms DESC);

CREATE TABLE IF NOT EXISTS mindmap_note_links (
  mindmap_id    TEXT    NOT NULL REFERENCES mindmaps(id) ON DELETE CASCADE,
  node_id       TEXT    NOT NULL,
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  created_at_ms INTEGER NOT NULL,
  PRIMARY KEY (mindmap_id, node_id, note_id)
);
CREATE INDEX IF NOT EXISTS idx_mindmap_note_links_note ON mindmap_note_links(note_id);

-- ============================================================================
-- 6. Multi-Device Server-First Sync & Idempotency
-- ============================================================================

CREATE TABLE IF NOT EXISTS sync_change_log (
  seq            INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_id       TEXT    NOT NULL,
  entity_type    TEXT    NOT NULL CHECK (entity_type IN ('note', 'note_comment', 'mindmap', 'attachment', 'tag', 'tag_style', 'saved_filter', 'note_share', 'user_preference')),
  entity_id      TEXT    NOT NULL,
  op             TEXT    NOT NULL CHECK (op IN ('UPSERT', 'DELETE')),
  revision       INTEGER NOT NULL DEFAULT 1,
  occurred_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sync_change_log_owner_seq ON sync_change_log(owner_id, seq ASC);
CREATE INDEX IF NOT EXISTS idx_sync_change_log_entity ON sync_change_log(entity_type, entity_id, seq DESC);

CREATE TABLE IF NOT EXISTS idempotency_records (
  owner_id        TEXT    NOT NULL,
  idempotency_key TEXT    NOT NULL,
  method_path     TEXT    NOT NULL,
  request_hash    TEXT    NOT NULL,
  status_code     INTEGER NOT NULL,
  response_json   TEXT    NOT NULL,
  created_at_ms   INTEGER NOT NULL,
  expires_at_ms   INTEGER NOT NULL,
  PRIMARY KEY (owner_id, idempotency_key, method_path)
);
CREATE INDEX IF NOT EXISTS idx_idempotency_expires ON idempotency_records(expires_at_ms);

-- ============================================================================
-- 7. Legacy Migration (mymemos / chouchou) & Lossless Extension Archive
-- ============================================================================

CREATE TABLE IF NOT EXISTS import_jobs (
  id                   TEXT    PRIMARY KEY,
  source_kind          TEXT    NOT NULL CHECK (source_kind IN ('mymemos', 'chouchou')),
  source_schema_ver    TEXT    NOT NULL DEFAULT '',
  source_db_sha256     TEXT    NOT NULL DEFAULT '',
  source_hashes_json   TEXT    NOT NULL DEFAULT '{}',
  source_wal_present   INTEGER NOT NULL CHECK (source_wal_present IN (0, 1)) DEFAULT 0,
  source_fingerprint   TEXT    NOT NULL DEFAULT '',
  status               TEXT    NOT NULL CHECK (status IN ('created', 'uploading', 'snapshotted', 'preflight_ok', 'preflight_failed', 'running', 'completed', 'failed', 'rolled_back', 'cancelled')) DEFAULT 'created',
  account_policy_json  TEXT    NOT NULL DEFAULT '{}',
  share_policy         TEXT    NOT NULL CHECK (share_policy IN ('disable_all', 'preserve_active')) DEFAULT 'disable_all',
  dry_run_summary_json TEXT    NOT NULL DEFAULT '{}',
  report_json          TEXT    NOT NULL DEFAULT '{}',
  error_message        TEXT    NOT NULL DEFAULT '',
  initiated_by         TEXT    NOT NULL REFERENCES users(id),
  created_at_ms        INTEGER NOT NULL,
  updated_at_ms        INTEGER NOT NULL,
  finished_at_ms       INTEGER DEFAULT NULL
);

CREATE TABLE IF NOT EXISTS import_entity_map (
  source_fingerprint TEXT    NOT NULL,
  source_table       TEXT    NOT NULL,
  source_key         TEXT    NOT NULL,
  target_table       TEXT    NOT NULL,
  target_id          TEXT    NOT NULL,
  import_job_id      TEXT    NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,
  created_at_ms      INTEGER NOT NULL,
  PRIMARY KEY (source_fingerprint, source_table, source_key)
);
CREATE INDEX IF NOT EXISTS idx_import_entity_map_target ON import_entity_map(target_table, target_id);

CREATE TABLE IF NOT EXISTS legacy_import_extensions (
  id                 TEXT    PRIMARY KEY,
  import_job_id      TEXT    NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,
  source_kind        TEXT    NOT NULL,
  source_table       TEXT    NOT NULL,
  source_key         TEXT    NOT NULL,
  target_entity_type TEXT    DEFAULT NULL,
  target_entity_id   TEXT    DEFAULT NULL,
  extension_kind     TEXT    NOT NULL CHECK (extension_kind IN ('unknown_table', 'unknown_column', 'unknown_json_keys', 'deferred_feature', 'quarantined_orphan')),
  raw_payload_json   TEXT    NOT NULL,
  created_at_ms      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_legacy_ext_target ON legacy_import_extensions(target_entity_type, target_entity_id);
CREATE INDEX IF NOT EXISTS idx_legacy_ext_job ON legacy_import_extensions(import_job_id, extension_kind);
