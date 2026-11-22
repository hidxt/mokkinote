package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

var (
	ErrBootstrapLocked      = errors.New("instance is already initialized")
	ErrInvalidSetupToken    = errors.New("invalid or expired setup token")
	ErrInsecureTransport    = errors.New("recovery key delivery requires HTTPS or loopback access (M4)")
	ErrInvalidUsername      = errors.New("username must be 3-32 characters of letters, digits, '.', '_', or '-'")
	ErrRecoveryConfirmFail  = errors.New("recovery key verification failed")
	usernamePattern         = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{2,31}$`)
)

// BootstrapStatus represents GET /api/v1/bootstrap/status.
type BootstrapStatus struct {
	Initialized          bool   `json:"initialized"`
	RecoveryKeyConfirmed bool   `json:"recoveryKeyConfirmed"`
	SetupTokenRequired   bool   `json:"setupTokenRequired"`
	Version              string `json:"version"`
}

// BootstrapInitRequest represents POST /api/v1/bootstrap/init.
type BootstrapInitRequest struct {
	SetupToken       string `json:"setupToken"`
	Username         string `json:"username"`
	DisplayName      string `json:"displayName"`
	Password         string `json:"password"`
	InstanceTimezone string `json:"instanceTimezone"`
	SiteTitle        string `json:"siteTitle"`
	SiteDescription  string `json:"siteDescription"`
}

// BootstrapInitResult represents POST /api/v1/bootstrap/init response payload.
type BootstrapInitResult struct {
	User                               UserDTO   `json:"user"`
	AccessToken                        string    `json:"accessToken"`
	AccessTokenExpiresAt               time.Time `json:"accessTokenExpiresAt"`
	RefreshToken                       string    `json:"-"` // Sent via HttpOnly cookie for Web
	RefreshTokenExpiresAt              time.Time `json:"-"`
	RecoveryKey                        string    `json:"recoveryKey,omitempty"`
	RecoveryKeyFingerprint             string    `json:"recoveryKeyFingerprint"`
	RecoveryKeyAcknowledgementRequired bool      `json:"recoveryKeyAcknowledgementRequired"`
}

// EnsureBootstrapRow initializes the singleton instance_bootstrap row on a fresh database.
// If a fresh one-time setup token is generated, it is returned once for stderr printing.
func (s *Service) EnsureBootstrapRow(ctx context.Context, configuredToken string) (string, error) {
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	expMs := now.Add(SetupTokenTTL).UnixMilli()
	var emittedToken string

	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var initialized int
		var existingHash string
		var existingExp int64
		scanErr := conn.QueryRowContext(ctx,
			`SELECT initialized, setup_token_hash, setup_token_expires_ms FROM instance_bootstrap WHERE singleton = 1`,
		).Scan(&initialized, &existingHash, &existingExp)

		if scanErr == nil {
			if initialized == 1 {
				return nil
			}
			// Refresh expired or missing setup token while uninitialized.
			if existingHash != "" && existingExp > nowMs && strings.TrimSpace(configuredToken) == "" {
				return nil
			}
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return scanErr
		}

		token := strings.TrimSpace(configuredToken)
		if token == "" {
			var genErr error
			token, genErr = GenerateOpaqueToken(SetupTokenPrefix, 24)
			if genErr != nil {
				return genErr
			}
			emittedToken = token
		}
		tokenHash := SHA256Hex(token)

		_, execErr := conn.ExecContext(ctx, `
			INSERT INTO instance_bootstrap (singleton, initialized, setup_token_hash, setup_token_expires_ms, recovery_key_confirmed)
			VALUES (1, 0, ?, ?, 0)
			ON CONFLICT(singleton) DO UPDATE SET
				setup_token_hash = excluded.setup_token_hash,
				setup_token_expires_ms = excluded.setup_token_expires_ms
			WHERE instance_bootstrap.initialized = 0
		`, tokenHash, expMs)
		return execErr
	})
	return emittedToken, err
}

// InstanceInfo represents GET /api/v1/instance/info public minimal metadata.
type InstanceInfo struct {
	SiteTitle       string `json:"siteTitle"`
	SiteDescription string `json:"siteDescription"`
	Timezone        string `json:"timezone"`
	Version         string `json:"version"`
	Initialized     bool   `json:"initialized"`
}

// GetInstanceInfo returns minimal public metadata without leaking private settings.
func (s *Service) GetInstanceInfo(ctx context.Context) (*InstanceInfo, error) {
	status, err := s.GetBootstrapStatus(ctx)
	if err != nil {
		return nil, err
	}
	info := &InstanceInfo{
		SiteTitle:       "MokkiNote",
		SiteDescription: "",
		Timezone:        s.cfg.DefaultTZ,
		Version:         config.AppVersion,
		Initialized:     status.Initialized,
	}

	var profileRaw, tzRaw string
	if err := s.store.Reader().QueryRowContext(ctx,
		`SELECT value_json FROM instance_settings WHERE key = 'site_profile'`,
	).Scan(&profileRaw); err == nil && profileRaw != "" {
		var p struct {
			Title       string `json:"title"`
			Description string `json:"description"`
		}
		if json.Unmarshal([]byte(profileRaw), &p) == nil {
			if p.Title != "" {
				info.SiteTitle = p.Title
			}
			info.SiteDescription = p.Description
		}
	}
	if err := s.store.Reader().QueryRowContext(ctx,
		`SELECT value_json FROM instance_settings WHERE key = 'timezone'`,
	).Scan(&tzRaw); err == nil && tzRaw != "" {
		var t struct {
			IANA string `json:"iana"`
		}
		if json.Unmarshal([]byte(tzRaw), &t) == nil && t.IANA != "" {
			info.Timezone = t.IANA
		}
	}
	return info, nil
}

// GetBootstrapStatus returns minimal public bootstrap readiness metadata.
func (s *Service) GetBootstrapStatus(ctx context.Context) (*BootstrapStatus, error) {
	var initialized, recoveryConfirmed int
	err := s.store.Reader().QueryRowContext(ctx,
		`SELECT initialized, recovery_key_confirmed FROM instance_bootstrap WHERE singleton = 1`,
	).Scan(&initialized, &recoveryConfirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return &BootstrapStatus{
			Initialized:          false,
			RecoveryKeyConfirmed: false,
			SetupTokenRequired:   true,
			Version:              config.AppVersion,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return &BootstrapStatus{
		Initialized:          initialized == 1,
		RecoveryKeyConfirmed: recoveryConfirmed == 1,
		SetupTokenRequired:   initialized == 0,
		Version:              config.AppVersion,
	}, nil
}

// InitAdmin performs race-safe first-admin initialization inside BEGIN IMMEDIATE (S12 / TC-SEC-S12).
func (s *Service) InitAdmin(ctx context.Context, req BootstrapInitRequest, clientIP, clientType, userAgent string, isSecureOrLoopback bool) (*BootstrapInitResult, error) {
	username := strings.TrimSpace(req.Username)
	if !usernamePattern.MatchString(username) {
		return nil, ErrInvalidUsername
	}
	if err := mrypto.ValidatePasswordPolicy(req.Password); err != nil {
		return nil, err
	}
	tz := strings.TrimSpace(req.InstanceTimezone)
	if tz == "" {
		tz = s.cfg.DefaultTZ
	}
	if err := config.ValidateTimezone(tz); err != nil {
		return nil, err
	}
	setupToken := strings.TrimSpace(req.SetupToken)
	if setupToken == "" {
		return nil, ErrInvalidSetupToken
	}

	// M4: Refuse to disclose plaintext RecoveryKey over non-HTTPS non-loopback HTTP.
	s.recoveryMu.Lock()
	pendingRecovery := s.pendingRecoveryKey
	s.recoveryMu.Unlock()
	if pendingRecovery != "" && !isSecureOrLoopback {
		return nil, ErrInsecureTransport
	}

	// Hash password outside the write lock to avoid blocking SQLite writer during Argon2id.
	passwordHash, err := mrypto.HashPassword(req.Password)
	if err != nil {
		return nil, fmt.Errorf("hash admin password: %w", err)
	}

	submittedHash := SHA256Hex(setupToken)
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	userID := NewUUIDv7()
	sessionID := NewUUIDv7()
	refreshPlain, err := GenerateOpaqueToken(RefreshTokenPrefix, 32)
	if err != nil {
		return nil, err
	}
	refreshHash := SHA256Hex(refreshPlain)
	refreshExp := now.Add(RefreshTokenTTL)

	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = username
	}
	siteTitle := strings.TrimSpace(req.SiteTitle)
	if siteTitle == "" {
		siteTitle = "MokkiNote"
	}
	siteDesc := strings.TrimSpace(req.SiteDescription)
	if clientType == "" {
		clientType = "web"
	}

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var initialized int
		var storedHash string
		var expiresMs int64
		scanErr := conn.QueryRowContext(ctx,
			`SELECT initialized, setup_token_hash, setup_token_expires_ms FROM instance_bootstrap WHERE singleton = 1`,
		).Scan(&initialized, &storedHash, &expiresMs)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return ErrInvalidSetupToken
		}
		if scanErr != nil {
			return scanErr
		}
		if initialized == 1 {
			return ErrBootstrapLocked
		}
		if storedHash == "" || expiresMs < nowMs || subtle.ConstantTimeCompare([]byte(submittedHash), []byte(storedHash)) != 1 {
			return ErrInvalidSetupToken
		}

		// Singleton atomic claim (S12).
		res, execErr := conn.ExecContext(ctx, `
			UPDATE instance_bootstrap
			SET initialized = 1,
				setup_token_hash = '',
				setup_token_expires_ms = 0,
				initialized_by_user_id = ?,
				initialized_at_ms = ?
			WHERE singleton = 1 AND initialized = 0
		`, userID, nowMs)
		if execErr != nil {
			return execErr
		}
		affected, _ := res.RowsAffected()
		if affected != 1 {
			return ErrBootstrapLocked
		}

		if _, execErr = conn.ExecContext(ctx, `
			INSERT INTO users (id, username, role, status, display_name, email, bio, password_hash, password_algo, token_version, created_at_ms, updated_at_ms)
			VALUES (?, ?, 'ADMIN', 'ACTIVE', ?, '', '', ?, 'argon2id', 1, ?, ?)
		`, userID, username, displayName, passwordHash, nowMs, nowMs); execErr != nil {
			return execErr
		}

		if _, execErr = conn.ExecContext(ctx, `
			INSERT INTO user_preferences (user_id, locale, appearance, material, palette, default_visibility, week_start_day, editor_mode, extra_json, revision, updated_at_ms)
			VALUES (?, 'zh-Hans', 'system', 'glass', 'mokki', 'PRIVATE', 1, 'split', '{}', 1, ?)
		`, userID, nowMs); execErr != nil {
			return execErr
		}

		if _, execErr = conn.ExecContext(ctx, `
			INSERT INTO sessions (id, user_id, refresh_token_hash, device_name, client_type, user_agent, ip_address, created_at_ms, last_seen_at_ms, expires_at_ms)
			VALUES (?, ?, ?, 'Initial Setup', ?, ?, ?, ?, ?, ?)
		`, sessionID, userID, refreshHash, sanitizeClientType(clientType), truncateStr(userAgent, 512), clientIP, nowMs, nowMs, refreshExp.UnixMilli()); execErr != nil {
			return execErr
		}

		// Seed default instance settings (DEC-008: attachment encryption_enabled = false by default).
		siteProfileJSON, _ := json.Marshal(map[string]any{"title": siteTitle, "description": siteDesc, "locale": "zh-Hans"})
		tzJSON, _ := json.Marshal(map[string]any{"iana": tz, "configured": true})
		attPolicyJSON, _ := json.Marshal(map[string]any{
			"encryption_enabled": false,
			"active_key_version": s.keys.ActiveAttachKeyVer,
			"upload_limit_bytes": 31457280,
			"chunk_size_bytes":   65536,
		})
		notePolicyJSON, _ := json.Marshal(map[string]any{
			"max_content_bytes":  65536,
			"default_visibility": "PRIVATE",
			"reactions":          []string{"👍", "👎", "❤️", "🎉", "😄", "😕", "😢", "😡"},
		})
		regJSON, _ := json.Marshal(map[string]any{"public_registration_enabled": false})

		defaults := map[string]string{
			"site_profile":      string(siteProfileJSON),
			"timezone":          string(tzJSON),
			"attachment_policy": string(attPolicyJSON),
			"note_policy":       string(notePolicyJSON),
			"registration":      string(regJSON),
		}
		for k, v := range defaults {
			if _, execErr = conn.ExecContext(ctx, `
				INSERT INTO instance_settings (key, value_json, updated_by, updated_at_ms)
				VALUES (?, ?, ?, ?)
				ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_by = excluded.updated_by, updated_at_ms = excluded.updated_at_ms
			`, k, v, userID, nowMs); execErr != nil {
				return execErr
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	accessToken, accessExp, err := GenerateAccessToken(s.keys.JWTSigningKey[:], userID, "ADMIN", sessionID, 1, now)
	if err != nil {
		return nil, err
	}

	// Consume one-time plaintext recovery key from memory after returning it to the winning admin.
	s.recoveryMu.Lock()
	deliveredRecovery := s.pendingRecoveryKey
	s.pendingRecoveryKey = ""
	s.recoveryMu.Unlock()

	return &BootstrapInitResult{
		User: UserDTO{
			ID:                     userID,
			Username:               username,
			Role:                   "ADMIN",
			Status:                 "ACTIVE",
			DisplayName:            displayName,
			TwoFactorEnabled:       false,
			RecoveryCodesRemaining: 0,
			CreatedAt:              now,
			UpdatedAt:              now,
		},
		AccessToken:                        accessToken,
		AccessTokenExpiresAt:               accessExp,
		RefreshToken:                       refreshPlain,
		RefreshTokenExpiresAt:              refreshExp,
		RecoveryKey:                        deliveredRecovery,
		RecoveryKeyFingerprint:             s.manifestFingerprint,
		RecoveryKeyAcknowledgementRequired: true,
	}, nil
}

// AcknowledgeRecovery verifies the admin's offline recovery key copy and marks recovery_key_confirmed=1 (TC-SEC-S06-A).
func (s *Service) AcknowledgeRecovery(ctx context.Context, userID, submittedRecoveryKey string) error {
	submitted := strings.TrimSpace(submittedRecoveryKey)
	if submitted == "" {
		return ErrRecoveryConfirmFail
	}
	// Accept either exact full recovery key OR exact stored fingerprint match.
	valid := mrypto.VerifyRecoveryKeyFingerprint(submitted, s.manifestFingerprint) ||
		subtle.ConstantTimeCompare([]byte(submitted), []byte(s.manifestFingerprint)) == 1
	if !valid {
		return ErrRecoveryConfirmFail
	}

	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `
			UPDATE instance_bootstrap
			SET recovery_key_confirmed = 1
			WHERE singleton = 1 AND initialized = 1
		`)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrRecoveryConfirmFail
		}
		return nil
	})
}

func sanitizeClientType(ct string) string {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "web", "pwa", "windows", "macos", "android", "ios", "cli":
		return strings.ToLower(strings.TrimSpace(ct))
	default:
		return "web"
	}
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
