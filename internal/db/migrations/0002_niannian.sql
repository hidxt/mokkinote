-- MokkiNote v1.1.0 Niannian ("念念") independent schema extension
-- Note: Executed by internal/db/migrator.go inside an outer BEGIN IMMEDIATE transaction.
-- Strictly independent from old/chouchou; enforces PRAGMA foreign_keys = ON, UUID TEXT PKs, and UTC *_ms timestamps.

-- ============================================================================
-- 1. Admin BYOK Multimodal AI Providers (API keys encrypted at rest via KEK_attach)
-- ============================================================================

CREATE TABLE IF NOT EXISTS ai_providers (
  id                 TEXT    PRIMARY KEY,
  name               TEXT    NOT NULL,
  provider_type      TEXT    NOT NULL CHECK (provider_type IN ('openai_compatible', 'anthropic', 'gemini')),
  base_url           TEXT    NOT NULL,
  api_key_nonce      BLOB    NOT NULL,
  api_key_ciphertext BLOB    NOT NULL,
  api_key_version    INTEGER NOT NULL DEFAULT 1,
  api_key_hint       TEXT    NOT NULL DEFAULT '',
  chat_model         TEXT    NOT NULL DEFAULT '',
  vision_model       TEXT    NOT NULL DEFAULT '',
  stt_model          TEXT    NOT NULL DEFAULT '',
  enabled            INTEGER NOT NULL CHECK (enabled IN (0, 1)) DEFAULT 1,
  is_default         INTEGER NOT NULL CHECK (is_default IN (0, 1)) DEFAULT 0,
  created_by         TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  created_at_ms      INTEGER NOT NULL,
  updated_at_ms      INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_providers_single_default ON ai_providers(is_default) WHERE is_default = 1;
CREATE INDEX IF NOT EXISTS idx_ai_providers_enabled ON ai_providers(enabled, is_default DESC, updated_at_ms DESC);

-- ============================================================================
-- 2. Per-User Niannian Companion Preferences
-- ============================================================================

CREATE TABLE IF NOT EXISTS niannian_settings (
  user_id               TEXT    PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  companion_name        TEXT    NOT NULL DEFAULT '小念',
  persona_prompt        TEXT    NOT NULL DEFAULT '',
  auto_extract_memories INTEGER NOT NULL CHECK (auto_extract_memories IN (0, 1)) DEFAULT 1,
  particle_density      TEXT    NOT NULL CHECK (particle_density IN ('low', 'medium', 'high')) DEFAULT 'medium',
  updated_at_ms         INTEGER NOT NULL
);

-- ============================================================================
-- 3. Niannian Moments (3D Photo Particle / Chat / Cinematic Diary Lifecycle)
-- ============================================================================

CREATE TABLE IF NOT EXISTS niannian_moments (
  id                   TEXT    PRIMARY KEY,
  owner_id             TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  title                TEXT    NOT NULL DEFAULT '',
  attachment_id        TEXT    DEFAULT NULL REFERENCES attachments(id) ON DELETE SET NULL,
  moment_date          TEXT    NOT NULL CHECK (length(moment_date) = 10),
  status               TEXT    NOT NULL CHECK (status IN ('chatting', 'diary_ready', 'saved')) DEFAULT 'chatting',
  diary_title          TEXT    NOT NULL DEFAULT '',
  diary_content        TEXT    NOT NULL DEFAULT '',
  diary_revision       INTEGER NOT NULL DEFAULT 0,
  saved_note_id        TEXT    DEFAULT NULL REFERENCES notes(id) ON DELETE SET NULL,
  save_idempotency_key TEXT    DEFAULT NULL UNIQUE,
  revision             INTEGER NOT NULL DEFAULT 1,
  created_at_ms        INTEGER NOT NULL,
  updated_at_ms        INTEGER NOT NULL,
  deleted_at_ms        INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_niannian_moments_owner_recent ON niannian_moments(owner_id, deleted_at_ms, updated_at_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_niannian_moments_owner_date ON niannian_moments(owner_id, deleted_at_ms, moment_date DESC, created_at_ms DESC);
CREATE INDEX IF NOT EXISTS idx_niannian_moments_attachment ON niannian_moments(attachment_id) WHERE attachment_id IS NOT NULL;

-- ============================================================================
-- 4. Niannian Conversation Messages
-- ============================================================================

CREATE TABLE IF NOT EXISTS niannian_messages (
  id                TEXT    PRIMARY KEY,
  moment_id         TEXT    NOT NULL REFERENCES niannian_moments(id) ON DELETE CASCADE,
  owner_id          TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  seq               INTEGER NOT NULL CHECK (seq >= 1),
  role              TEXT    NOT NULL CHECK (role IN ('user', 'assistant')),
  content           TEXT    NOT NULL,
  input_mode        TEXT    NOT NULL CHECK (input_mode IN ('text', 'voice', 'photo_greeting')) DEFAULT 'text',
  client_message_id TEXT    DEFAULT NULL,
  created_at_ms     INTEGER NOT NULL,
  UNIQUE (moment_id, seq),
  UNIQUE (owner_id, moment_id, client_message_id)
);
CREATE INDEX IF NOT EXISTS idx_niannian_messages_moment_seq ON niannian_messages(moment_id, seq ASC);

-- ============================================================================
-- 5. Niannian Traceable Long-Term Memories ("小念记得")
-- ============================================================================

CREATE TABLE IF NOT EXISTS niannian_memories (
  id               TEXT    PRIMARY KEY,
  owner_id         TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  content          TEXT    NOT NULL,
  source_type      TEXT    NOT NULL CHECK (source_type IN ('auto_extracted', 'user_manual')) DEFAULT 'auto_extracted',
  source_moment_id TEXT    DEFAULT NULL REFERENCES niannian_moments(id) ON DELETE SET NULL,
  source_quote     TEXT    NOT NULL DEFAULT '',
  created_at_ms    INTEGER NOT NULL,
  updated_at_ms    INTEGER NOT NULL,
  deleted_at_ms    INTEGER DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_niannian_memories_owner_active ON niannian_memories(owner_id, deleted_at_ms, created_at_ms DESC);
