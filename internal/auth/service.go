package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

const (
	totpIssuer        = "MokkiNote"
	totpAADPrefix     = "mokkinote:totp:v1|"
	recoveryCodeCount = 10
	recoveryCodeBytes = 10 // 80 bits entropy per code
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrAccountDisabled    = errors.New("account is locked or archived")
	ErrTwoFactorRequired  = errors.New("two-factor authentication required")
	ErrInvalidTwoFactor   = errors.New("invalid two-factor code")
	ErrTwoFactorNotSetup  = errors.New("two-factor setup has not been started")
	ErrTwoFactorAlreadyOn = errors.New("two-factor authentication is already enabled")
	ErrTwoFactorNotOn     = errors.New("two-factor authentication is not enabled")
	ErrRateLimited        = errors.New("too many attempts; try again later")
	ErrUnauthorized       = errors.New("authentication required")
	ErrForbidden          = errors.New("forbidden")
	ErrNotFound           = errors.New("resource not found")
	ErrRevisionConflict   = errors.New("resource revision mismatch")
	ErrValidation         = errors.New("validation failed")
)

// RateLimitError carries retry metadata for 429 RATE_LIMITED responses.
type RateLimitError struct {
	LockedUntil time.Time
}

func (e *RateLimitError) Error() string { return ErrRateLimited.Error() }
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// TwoFactorChallengeError carries challenge metadata for 428 TWO_FACTOR_REQUIRED responses.
type TwoFactorChallengeError struct {
	ChallengeToken string
	ExpiresAt      time.Time
}

func (e *TwoFactorChallengeError) Error() string { return ErrTwoFactorRequired.Error() }
func (e *TwoFactorChallengeError) Unwrap() error { return ErrTwoFactorRequired }

// RevisionConflictError carries the current server snapshot for 409 REVISION_CONFLICT.
type RevisionConflictError struct {
	EntityType      string
	EntityID        string
	ExpectedRev     int64
	ServerRev       int64
	ServerUpdatedAt time.Time
	ServerSnapshot  any
}

func (e *RevisionConflictError) Error() string { return ErrRevisionConflict.Error() }
func (e *RevisionConflictError) Unwrap() error { return ErrRevisionConflict }

type UserDTO struct {
	ID                     string    `json:"id"`
	Username               string    `json:"username"`
	Role                   string    `json:"role"`
	Status                 string    `json:"status"`
	DisplayName            string    `json:"displayName"`
	Email                  string    `json:"email"`
	Bio                    string    `json:"bio"`
	TwoFactorEnabled       bool      `json:"twoFactorEnabled"`
	RecoveryCodesRemaining int       `json:"recoveryCodesRemaining"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

type AuthTokensResult struct {
	User                  UserDTO   `json:"user"`
	AccessToken           string    `json:"accessToken"`
	AccessTokenExpiresAt  time.Time `json:"accessTokenExpiresAt"`
	SessionID             string    `json:"sessionId"`
	RefreshToken          string    `json:"-"`
	RefreshTokenExpiresAt time.Time `json:"-"`
}

type SessionDTO struct {
	ID         string    `json:"id"`
	DeviceName string    `json:"deviceName"`
	ClientType string    `json:"clientType"`
	UserAgent  string    `json:"userAgent"`
	IPAddress  string    `json:"ipAddress"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	IsCurrent  bool      `json:"isCurrent"`
}

type PATDTO struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"tokenPrefix"`
	Scopes      []string   `json:"scopes"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	CreatedAt   time.Time  `json:"createdAt"`
	Token       string     `json:"-"` // Only returned once on creation via CreatePatData
}

type TwoFactorStatusDTO struct {
	Enabled                bool       `json:"enabled"`
	RecoveryCodesRemaining int        `json:"recoveryCodesRemaining"`
	EnrolledAt             *time.Time `json:"enrolledAt"`
}

type TwoFactorSetupDTO struct {
	Secret     string `json:"secret"`
	OtpauthURI string `json:"otpauthUri"`
}

type PreferencesDTO struct {
	Locale            string    `json:"locale"`
	Appearance        string    `json:"appearance"`
	Material          string    `json:"material"`
	Palette           string    `json:"palette"`
	DefaultVisibility string    `json:"defaultVisibility"`
	WeekStartDay      int       `json:"weekStartDay"`
	EditorMode        string    `json:"editorMode"`
	Revision          int64     `json:"revision"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type PreferencesPatch struct {
	Locale            *string `json:"locale"`
	Appearance        *string `json:"appearance"`
	Material          *string `json:"material"`
	Palette           *string `json:"palette"`
	DefaultVisibility *string `json:"defaultVisibility"`
	WeekStartDay      *int    `json:"weekStartDay"`
	EditorMode        *string `json:"editorMode"`
	ExpectedRevision  int64   `json:"expectedRevision"`
}

// AuthenticatedPrincipal is attached to request context after Bearer JWT or PAT verification.
type AuthenticatedPrincipal struct {
	UserID       string
	Username     string
	Role         string
	SessionID    string // Empty for PAT
	TokenVersion int64
	AuthMethod   string // "jwt" or "pat"
}

// Service implements MokkiNote authentication, bootstrap, 2FA, sessions, PATs, and user preferences.
type Service struct {
	store               *db.Store
	cfg                 *config.Config
	keys                *mrypto.UnlockedKeys
	manifestFingerprint string
	clock               Clock
	limiter             *RateLimiter

	recoveryMu         sync.Mutex
	pendingRecoveryKey string

	// Tracks consumed 2FA challenge JTIs until expiry so a succeeded challenge cannot be replayed (M8).
	usedChallengesMu sync.Mutex
	usedChallenges   map[string]time.Time
}

func NewService(store *db.Store, cfg *config.Config, keys *mrypto.UnlockedKeys, manifestFingerprint, pendingRecoveryKey string, clock Clock) *Service {
	if clock == nil {
		clock = RealClock{}
	}
	return &Service{
		store:               store,
		cfg:                 cfg,
		keys:                keys,
		manifestFingerprint: manifestFingerprint,
		clock:               clock,
		limiter:             NewRateLimiter(store, clock),
		pendingRecoveryKey:  pendingRecoveryKey,
		usedChallenges:      make(map[string]time.Time),
	}
}

// Login authenticates username + password. If 2FA is enabled, returns *TwoFactorChallengeError (428).
func (s *Service) Login(ctx context.Context, username, password, deviceName, clientType, clientIP, userAgent string) (*AuthTokensResult, error) {
	username = strings.TrimSpace(username)
	allowed, lockedUntil, err := s.limiter.Check(ctx, "login", clientIP, username)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, &RateLimitError{LockedUntil: lockedUntil}
	}

	u, err := s.loadUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if u == nil || u.passwordAlgo != "argon2id" {
		_, _, _ = s.limiter.RecordFailure(ctx, "login", clientIP, username)
		return nil, ErrInvalidCredentials
	}
	ok, err := mrypto.VerifyPassword(password, u.passwordHash)
	if err != nil || !ok {
		_, _, _ = s.limiter.RecordFailure(ctx, "login", clientIP, username)
		return nil, ErrInvalidCredentials
	}
	if u.status != "ACTIVE" {
		return nil, ErrAccountDisabled
	}

	_ = s.limiter.Reset(ctx, "login", clientIP, username)

	// Check if 2FA is enabled for this user.
	tfEnabled, err := s.isTwoFactorEnabled(ctx, u.id)
	if err != nil {
		return nil, err
	}
	if tfEnabled {
		fp := SHA256Hex(clientIP + "|" + userAgent)
		chToken, exp, _, err := GenerateChallengeToken(s.keys.JWTSigningKey[:], u.id, fp, s.clock.Now())
		if err != nil {
			return nil, err
		}
		return nil, &TwoFactorChallengeError{
			ChallengeToken: chToken,
			ExpiresAt:      exp,
		}
	}

	return s.issueSession(ctx, u, deviceName, clientType, clientIP, userAgent)
}

// VerifyTwoFactor completes step-2 login using a 6-digit TOTP code or one-time recovery code.
// M8: challengeToken is only invalidated upon verification success, expiry, or rate-limit lockout.
func (s *Service) VerifyTwoFactor(ctx context.Context, challengeToken, code, deviceName, clientType, clientIP, userAgent string) (*AuthTokensResult, error) {
	now := s.clock.Now()
	claims, err := ParseChallengeToken(s.keys.JWTSigningKey[:], strings.TrimSpace(challengeToken), now)
	if err != nil {
		return nil, ErrInvalidToken
	}
	if s.isChallengeConsumed(claims.ID, now) {
		return nil, ErrInvalidToken
	}

	allowed, lockedUntil, err := s.limiter.Check(ctx, "totp", clientIP, claims.Subject)
	if err != nil {
		return nil, err
	}
	if !allowed {
		s.consumeChallenge(claims.ID, claims.ExpiresAt.Time)
		return nil, &RateLimitError{LockedUntil: lockedUntil}
	}

	u, err := s.loadUserByID(ctx, claims.Subject)
	if err != nil {
		return nil, err
	}
	if u == nil || u.status != "ACTIVE" {
		return nil, ErrAccountDisabled
	}

	verified, err := s.verifyAndConsumeTwoFactorCode(ctx, u.id, strings.TrimSpace(code))
	if err != nil {
		return nil, err
	}
	if !verified {
		locked, until, _ := s.limiter.RecordFailure(ctx, "totp", clientIP, u.id)
		if locked {
			// M8: Invalidate challenge token when rate-limit lockout triggers.
			s.consumeChallenge(claims.ID, claims.ExpiresAt.Time)
			return nil, &RateLimitError{LockedUntil: until}
		}
		// M8: Single wrong attempt does NOT burn challengeToken so user can retry within threshold.
		return nil, ErrInvalidTwoFactor
	}

	s.consumeChallenge(claims.ID, claims.ExpiresAt.Time)
	_ = s.limiter.Reset(ctx, "totp", clientIP, u.id)
	return s.issueSession(ctx, u, deviceName, clientType, clientIP, userAgent)
}

// Refresh rotates a valid Refresh Token and returns a new Access + Refresh Token pair.
func (s *Service) Refresh(ctx context.Context, refreshToken, clientIP, userAgent string) (*AuthTokensResult, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return nil, ErrUnauthorized
	}
	oldHash := SHA256Hex(refreshToken)
	now := s.clock.Now()
	nowMs := now.UnixMilli()

	var sessionID, userID, deviceName, clientType string
	var expiresAtMs int64
	var revokedAtMs sql.NullInt64

	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, user_id, device_name, client_type, expires_at_ms, revoked_at_ms
		FROM sessions WHERE refresh_token_hash = ?
	`, oldHash).Scan(&sessionID, &userID, &deviceName, &clientType, &expiresAtMs, &revokedAtMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if revokedAtMs.Valid || expiresAtMs <= nowMs {
		// Reuse of a revoked token invalidates all sessions for safety.
		if revokedAtMs.Valid {
			_ = s.RevokeAllUserSessions(ctx, userID)
		}
		return nil, ErrUnauthorized
	}

	u, err := s.loadUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil || u.status != "ACTIVE" {
		return nil, ErrAccountDisabled
	}

	newRefreshPlain, err := GenerateOpaqueToken(RefreshTokenPrefix, 32)
	if err != nil {
		return nil, err
	}
	newHash := SHA256Hex(newRefreshPlain)
	newExp := now.Add(RefreshTokenTTL)

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, execErr := conn.ExecContext(ctx, `
			UPDATE sessions
			SET refresh_token_hash = ?, last_seen_at_ms = ?, expires_at_ms = ?, ip_address = ?, user_agent = ?
			WHERE id = ? AND refresh_token_hash = ? AND revoked_at_ms IS NULL
		`, newHash, nowMs, newExp.UnixMilli(), clientIP, truncateStr(userAgent, 512), sessionID, oldHash)
		if execErr != nil {
			return execErr
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrUnauthorized
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	accessToken, accessExp, err := GenerateAccessToken(s.keys.JWTSigningKey[:], u.id, u.role, sessionID, u.tokenVersion, now)
	if err != nil {
		return nil, err
	}
	dto, err := s.toUserDTO(ctx, u)
	if err != nil {
		return nil, err
	}
	return &AuthTokensResult{
		User:                  dto,
		AccessToken:           accessToken,
		AccessTokenExpiresAt:  accessExp,
		SessionID:             sessionID,
		RefreshToken:          newRefreshPlain,
		RefreshTokenExpiresAt: newExp,
	}, nil
}

// Logout revokes the session associated with either sessionID or refreshToken.
func (s *Service) Logout(ctx context.Context, sessionID, refreshToken string) error {
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if sessionID != "" {
			if _, err := conn.ExecContext(ctx,
				`UPDATE sessions SET revoked_at_ms = ? WHERE id = ? AND revoked_at_ms IS NULL`,
				nowMs, sessionID,
			); err != nil {
				return err
			}
		}
		if strings.TrimSpace(refreshToken) != "" {
			if _, err := conn.ExecContext(ctx,
				`UPDATE sessions SET revoked_at_ms = ? WHERE refresh_token_hash = ? AND revoked_at_ms IS NULL`,
				nowMs, SHA256Hex(strings.TrimSpace(refreshToken)),
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// RevokeAllUserSessions increments users.token_version and revokes all active sessions (S13).
func (s *Service) RevokeAllUserSessions(ctx context.Context, userID string) error {
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx,
			`UPDATE users SET token_version = token_version + 1, updated_at_ms = ? WHERE id = ?`,
			nowMs, userID,
		); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx,
			`UPDATE sessions SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`,
			nowMs, userID,
		)
		return err
	})
}

// AuthenticateBearer validates an Access Token JWT or Personal Access Token against live DB state.
func (s *Service) AuthenticateBearer(ctx context.Context, token string) (*AuthenticatedPrincipal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrUnauthorized
	}
	now := s.clock.Now()

	if strings.HasPrefix(token, PATPrefix) {
		tokenHash := SHA256Hex(token)
		var patID, userID, username, role, status string
		var tokenVersion int64
		var expiresAtMs, revokedAtMs sql.NullInt64
		err := s.store.Reader().QueryRowContext(ctx, `
			SELECT p.id, p.user_id, p.expires_at_ms, p.revoked_at_ms, u.username, u.role, u.status, u.token_version
			FROM personal_access_tokens p
			JOIN users u ON u.id = p.user_id
			WHERE p.token_hash = ?
		`, tokenHash).Scan(&patID, &userID, &expiresAtMs, &revokedAtMs, &username, &role, &status, &tokenVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUnauthorized
		}
		if err != nil {
			return nil, err
		}
		if revokedAtMs.Valid || (expiresAtMs.Valid && expiresAtMs.Int64 <= now.UnixMilli()) || status != "ACTIVE" {
			return nil, ErrUnauthorized
		}
		// Best-effort last_used_ms update synchronously on write pool or safely ignored if canceled.
		_ = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
			_, e := conn.ExecContext(ctx, `UPDATE personal_access_tokens SET last_used_ms = ? WHERE id = ?`, now.UnixMilli(), patID)
			return e
		})
		return &AuthenticatedPrincipal{
			UserID:       userID,
			Username:     username,
			Role:         role,
			TokenVersion: tokenVersion,
			AuthMethod:   "pat",
		}, nil
	}

	claims, err := ParseAccessToken(s.keys.JWTSigningKey[:], token, now)
	if err != nil {
		return nil, ErrUnauthorized
	}

	var username, role, status string
	var tokenVersion int64
	var sessionRevoked sql.NullInt64
	var sessionExpires int64
	err = s.store.Reader().QueryRowContext(ctx, `
		SELECT u.username, u.role, u.status, u.token_version, s.revoked_at_ms, s.expires_at_ms
		FROM users u
		JOIN sessions s ON s.id = ? AND s.user_id = u.id
		WHERE u.id = ?
	`, claims.SessionID, claims.Subject).Scan(&username, &role, &status, &tokenVersion, &sessionRevoked, &sessionExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if status != "ACTIVE" || tokenVersion != claims.TokenVersion || sessionRevoked.Valid || sessionExpires <= now.UnixMilli() {
		return nil, ErrUnauthorized
	}
	return &AuthenticatedPrincipal{
		UserID:       claims.Subject,
		Username:     username,
		Role:         role,
		SessionID:    claims.SessionID,
		TokenVersion: tokenVersion,
		AuthMethod:   "jwt",
	}, nil
}

// IssueMediaTicket creates a 15-minute session-bound, single-attachment read ticket (B3).
func (s *Service) IssueMediaTicket(ctx context.Context, principal *AuthenticatedPrincipal, attachmentID string) (string, time.Time, error) {
	if principal == nil || principal.SessionID == "" {
		return "", time.Time{}, ErrUnauthorized
	}
	return GenerateMediaTicket(s.keys.MediaTicketKey[:], principal.UserID, principal.SessionID, attachmentID, principal.TokenVersion, s.clock.Now())
}

// VerifyMediaTicket validates a media_ticket against live session revocation, token_version, and exact attachmentID (B3).
func (s *Service) VerifyMediaTicket(ctx context.Context, ticketStr, expectedAttachmentID string) (*AuthenticatedPrincipal, error) {
	now := s.clock.Now()
	claims, err := ParseMediaTicket(s.keys.MediaTicketKey[:], strings.TrimSpace(ticketStr), now)
	if err != nil {
		return nil, ErrUnauthorized
	}
	if subtle.ConstantTimeCompare([]byte(claims.AttachmentID), []byte(expectedAttachmentID)) != 1 {
		return nil, ErrForbidden
	}

	var username, role, status string
	var tokenVersion int64
	var sessionRevoked sql.NullInt64
	var sessionExpires int64
	err = s.store.Reader().QueryRowContext(ctx, `
		SELECT u.username, u.role, u.status, u.token_version, s.revoked_at_ms, s.expires_at_ms
		FROM users u
		JOIN sessions s ON s.id = ? AND s.user_id = u.id
		WHERE u.id = ?
	`, claims.SessionID, claims.Subject).Scan(&username, &role, &status, &tokenVersion, &sessionRevoked, &sessionExpires)
	if err != nil || status != "ACTIVE" || tokenVersion != claims.TokenVersion || sessionRevoked.Valid || sessionExpires <= now.UnixMilli() {
		return nil, ErrUnauthorized
	}
	return &AuthenticatedPrincipal{
		UserID:       claims.Subject,
		Username:     username,
		Role:         role,
		SessionID:    claims.SessionID,
		TokenVersion: tokenVersion,
		AuthMethod:   "media_ticket",
	}, nil
}

// GetMe returns the authenticated user's profile including 2FA state.
func (s *Service) GetMe(ctx context.Context, userID string) (*UserDTO, error) {
	u, err := s.loadUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, ErrNotFound
	}
	dto, err := s.toUserDTO(ctx, u)
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// UpdateMe updates displayName, email, or bio.
func (s *Service) UpdateMe(ctx context.Context, userID string, displayName, email, bio *string) (*UserDTO, error) {
	nowMs := s.clock.Now().UnixMilli()
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		sets := []string{"updated_at_ms = ?"}
		args := []any{nowMs}
		if displayName != nil {
			sets = append(sets, "display_name = ?")
			args = append(args, strings.TrimSpace(*displayName))
		}
		if email != nil {
			sets = append(sets, "email = ?")
			args = append(args, strings.TrimSpace(*email))
		}
		if bio != nil {
			sets = append(sets, "bio = ?")
			args = append(args, strings.TrimSpace(*bio))
		}
		args = append(args, userID)
		_, e := conn.ExecContext(ctx, `UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
		return e
	})
	if err != nil {
		return nil, err
	}
	return s.GetMe(ctx, userID)
}

// ChangePassword verifies current password (and 2FA code if enabled), updates Argon2id hash,
// increments token_version, and revokes all other sessions and PATs (S13).
func (s *Service) ChangePassword(ctx context.Context, userID, currentPassword, newPassword, totpCode string) error {
	if err := mrypto.ValidatePasswordPolicy(newPassword); err != nil {
		return err
	}
	u, err := s.loadUserByID(ctx, userID)
	if err != nil || u == nil {
		return ErrUnauthorized
	}
	ok, err := mrypto.VerifyPassword(currentPassword, u.passwordHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	tfEnabled, err := s.isTwoFactorEnabled(ctx, userID)
	if err != nil {
		return err
	}
	if tfEnabled {
		verified, err := s.verifyAndConsumeTwoFactorCode(ctx, userID, strings.TrimSpace(totpCode))
		if err != nil {
			return err
		}
		if !verified {
			return ErrInvalidTwoFactor
		}
	}

	newHash, err := mrypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx,
			`UPDATE users SET password_hash = ?, password_algo = 'argon2id', token_version = token_version + 1, updated_at_ms = ? WHERE id = ?`,
			newHash, nowMs, userID,
		); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE sessions SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`,
			nowMs, userID,
		); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx,
			`UPDATE personal_access_tokens SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`,
			nowMs, userID,
		)
		return err
	})
}

// ListSessions returns active sessions for userID.
func (s *Service) ListSessions(ctx context.Context, userID, currentSessionID string) ([]SessionDTO, error) {
	nowMs := s.clock.Now().UnixMilli()
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, device_name, client_type, user_agent, ip_address, created_at_ms, last_seen_at_ms, expires_at_ms
		FROM sessions
		WHERE user_id = ? AND revoked_at_ms IS NULL AND expires_at_ms > ?
		ORDER BY last_seen_at_ms DESC
	`, userID, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SessionDTO, 0)
	for rows.Next() {
		var item SessionDTO
		var createdMs, seenMs, expMs int64
		if err := rows.Scan(&item.ID, &item.DeviceName, &item.ClientType, &item.UserAgent, &item.IPAddress, &createdMs, &seenMs, &expMs); err != nil {
			return nil, err
		}
		item.CreatedAt = time.UnixMilli(createdMs).UTC()
		item.LastSeenAt = time.UnixMilli(seenMs).UTC()
		item.ExpiresAt = time.UnixMilli(expMs).UTC()
		item.IsCurrent = item.ID == currentSessionID
		out = append(out, item)
	}
	return out, rows.Err()
}

// RevokeSession revokes a single session owned by userID.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx,
			`UPDATE sessions SET revoked_at_ms = ? WHERE id = ? AND user_id = ? AND revoked_at_ms IS NULL`,
			nowMs, sessionID, userID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// CreatePAT creates a Personal Access Token with default wildcard scope, returning the plaintext token once.
func (s *Service) CreatePAT(ctx context.Context, userID, name string, expiresAt *time.Time) (*PATDTO, error) {
	return s.CreatePATWithScopes(ctx, userID, name, nil, expiresAt)
}

// CreatePATWithScopes creates a Personal Access Token with explicit scopes, returning the plaintext token once.
func (s *Service) CreatePATWithScopes(ctx context.Context, userID, name string, scopes []string, expiresAt *time.Time) (*PATDTO, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return nil, fmt.Errorf("%w: token name must be 1-128 characters", ErrValidation)
	}
	if len(scopes) == 0 {
		scopes = []string{"*"}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return nil, err
	}
	plain, err := GenerateOpaqueToken(PATPrefix, 32)
	if err != nil {
		return nil, err
	}
	id := NewUUIDv7()
	prefix := plain[:min(14, len(plain))]
	hash := SHA256Hex(plain)
	now := s.clock.Now()
	nowMs := now.UnixMilli()

	var expMs any
	if expiresAt != nil {
		expMs = expiresAt.UTC().UnixMilli()
	}

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO personal_access_tokens (id, user_id, name, token_prefix, token_hash, scopes_json, expires_at_ms, created_at_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, id, userID, name, prefix, hash, string(scopesJSON), expMs, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	return &PATDTO{
		ID:          id,
		Name:        name,
		TokenPrefix: prefix,
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
		CreatedAt:   now,
		Token:       plain,
	}, nil
}

// ListPATs returns metadata for all non-revoked PATs of userID (never returns plaintext tokens).
func (s *Service) ListPATs(ctx context.Context, userID string) ([]PATDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, name, token_prefix, scopes_json, last_used_ms, expires_at_ms, created_at_ms
		FROM personal_access_tokens
		WHERE user_id = ? AND revoked_at_ms IS NULL
		ORDER BY created_at_ms DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PATDTO, 0)
	for rows.Next() {
		var item PATDTO
		var scopesRaw string
		var lastUsed, exp sql.NullInt64
		var createdMs int64
		if err := rows.Scan(&item.ID, &item.Name, &item.TokenPrefix, &scopesRaw, &lastUsed, &exp, &createdMs); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(scopesRaw), &item.Scopes); err != nil || item.Scopes == nil {
			item.Scopes = []string{"*"}
		}
		item.CreatedAt = time.UnixMilli(createdMs).UTC()
		if lastUsed.Valid {
			t := time.UnixMilli(lastUsed.Int64).UTC()
			item.LastUsedAt = &t
		}
		if exp.Valid {
			t := time.UnixMilli(exp.Int64).UTC()
			item.ExpiresAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// RevokePAT revokes a PAT owned by userID.
func (s *Service) RevokePAT(ctx context.Context, userID, patID string) error {
	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx,
			`UPDATE personal_access_tokens SET revoked_at_ms = ? WHERE id = ? AND user_id = ? AND revoked_at_ms IS NULL`,
			nowMs, patID, userID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// GetTwoFactorStatus returns current 2FA status and remaining unused recovery codes.
func (s *Service) GetTwoFactorStatus(ctx context.Context, userID string) (*TwoFactorStatusDTO, error) {
	var enabled int
	var enrolledAtMs sql.NullInt64
	err := s.store.Reader().QueryRowContext(ctx, `SELECT enabled, enrolled_at_ms FROM user_totp WHERE user_id = ?`, userID).Scan(&enabled, &enrolledAtMs)
	if errors.Is(err, sql.ErrNoRows) {
		return &TwoFactorStatusDTO{Enabled: false, RecoveryCodesRemaining: 0}, nil
	}
	if err != nil {
		return nil, err
	}
	var remaining int
	var enrolledAt *time.Time
	if enabled == 1 {
		_ = s.store.Reader().QueryRowContext(ctx,
			`SELECT count(*) FROM user_recovery_codes WHERE user_id = ? AND used_at_ms IS NULL`, userID,
		).Scan(&remaining)
		if enrolledAtMs.Valid && enrolledAtMs.Int64 > 0 {
			t := time.UnixMilli(enrolledAtMs.Int64).UTC()
			enrolledAt = &t
		}
	}
	return &TwoFactorStatusDTO{
		Enabled:                enabled == 1,
		RecoveryCodesRemaining: remaining,
		EnrolledAt:             enrolledAt,
	}, nil
}

// SetupTwoFactor generates a new TOTP secret encrypted at rest (enabled=0 until EnableTwoFactor succeeds).
func (s *Service) SetupTwoFactor(ctx context.Context, userID, username string) (*TwoFactorSetupDTO, error) {
	enabled, err := s.isTwoFactorEnabled(ctx, userID)
	if err != nil {
		return nil, err
	}
	if enabled {
		return nil, ErrTwoFactorAlreadyOn
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      totpIssuer,
		AccountName: username,
		Period:      30,
		Digits:      otp.DigitsSix,
		Algorithm:   otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, fmt.Errorf("generate totp secret: %w", err)
	}

	nonce, ct, err := mrypto.SealAESGCM(s.keys.TOTPKey, []byte(totpAADPrefix+userID), []byte(key.Secret()))
	if err != nil {
		return nil, err
	}
	nowMs := s.clock.Now().UnixMilli()

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO user_totp (user_id, enabled, key_version, secret_nonce, secret_ciphertext, last_used_step, updated_at_ms)
			VALUES (?, 0, 1, ?, ?, 0, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				secret_nonce = excluded.secret_nonce,
				secret_ciphertext = excluded.secret_ciphertext,
				last_used_step = 0,
				updated_at_ms = excluded.updated_at_ms
			WHERE user_totp.enabled = 0
		`, userID, nonce, ct, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	return &TwoFactorSetupDTO{
		Secret:     key.Secret(),
		OtpauthURI: key.URL(),
	}, nil
}

// EnableTwoFactor verifies the initial 6-digit TOTP code, enables 2FA, and returns 10 recovery codes once.
func (s *Service) EnableTwoFactor(ctx context.Context, userID, code string) ([]string, error) {
	var enabled int
	var nonce, ct []byte
	err := s.store.Reader().QueryRowContext(ctx,
		`SELECT enabled, secret_nonce, secret_ciphertext FROM user_totp WHERE user_id = ?`, userID,
	).Scan(&enabled, &nonce, &ct)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTwoFactorNotSetup
	}
	if err != nil {
		return nil, err
	}
	if enabled == 1 {
		return nil, ErrTwoFactorAlreadyOn
	}

	secretBytes, err := mrypto.OpenAESGCM(s.keys.TOTPKey, []byte(totpAADPrefix+userID), nonce, ct)
	if err != nil {
		return nil, err
	}
	defer clear(secretBytes)

	matched, step := matchTOTPStep(string(secretBytes), strings.TrimSpace(code), s.clock.Now())
	if !matched {
		return nil, ErrInvalidTwoFactor
	}

	plainCodes, hashes, err := generateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}
	nowMs := s.clock.Now().UnixMilli()

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, e := conn.ExecContext(ctx, `
			UPDATE user_totp
			SET enabled = 1, last_used_step = ?, enrolled_at_ms = ?, updated_at_ms = ?
			WHERE user_id = ? AND enabled = 0
		`, step, nowMs, nowMs, userID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrTwoFactorAlreadyOn
		}
		if _, e = conn.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); e != nil {
			return e
		}
		for _, h := range hashes {
			if _, e = conn.ExecContext(ctx, `
				INSERT INTO user_recovery_codes (id, user_id, code_hash, created_at_ms) VALUES (?, ?, ?, ?)
			`, NewUUIDv7(), userID, h, nowMs); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return plainCodes, nil
}

// DisableTwoFactor requires current password + valid TOTP/recovery code, then disables 2FA and revokes other sessions.
func (s *Service) DisableTwoFactor(ctx context.Context, userID, currentSessionID, password, code string) error {
	u, err := s.loadUserByID(ctx, userID)
	if err != nil || u == nil {
		return ErrUnauthorized
	}
	ok, err := mrypto.VerifyPassword(password, u.passwordHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	enabled, err := s.isTwoFactorEnabled(ctx, userID)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrTwoFactorNotOn
	}
	verified, err := s.verifyAndConsumeTwoFactorCode(ctx, userID, strings.TrimSpace(code))
	if err != nil {
		return err
	}
	if !verified {
		return ErrInvalidTwoFactor
	}

	nowMs := s.clock.Now().UnixMilli()
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM user_totp WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx,
			`UPDATE sessions SET revoked_at_ms = ? WHERE user_id = ? AND id <> ? AND revoked_at_ms IS NULL`,
			nowMs, userID, currentSessionID,
		)
		return err
	})
}

// RegenerateRecoveryCodes verifies a live TOTP code and replaces all recovery codes atomically.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID, totpCode string) ([]string, error) {
	enabled, err := s.isTwoFactorEnabled(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrTwoFactorNotOn
	}
	verified, err := s.verifyTOTPOnlyAtomic(ctx, userID, strings.TrimSpace(totpCode))
	if err != nil {
		return nil, err
	}
	if !verified {
		return nil, ErrInvalidTwoFactor
	}
	plainCodes, hashes, err := generateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}
	nowMs := s.clock.Now().UnixMilli()
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); e != nil {
			return e
		}
		for _, h := range hashes {
			if _, e := conn.ExecContext(ctx, `
				INSERT INTO user_recovery_codes (id, user_id, code_hash, created_at_ms) VALUES (?, ?, ?, ?)
			`, NewUUIDv7(), userID, h, nowMs); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return plainCodes, nil
}

// OfflineResetTwoFactor implements the local-only CLI lockout escape hatch (S15 / TC-SEC-S15-B).
// Disables 2FA, deletes recovery codes, clears auth_rate_limits, increments token_version,
// and revokes ALL active sessions and PATs for username.
func OfflineResetTwoFactor(ctx context.Context, store *db.Store, username string) (string, error) {
	username = strings.TrimSpace(username)
	var userID string
	err := store.Reader().QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	nowMs := time.Now().UTC().UnixMilli()
	err = store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if _, e := conn.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); e != nil {
			return e
		}
		if _, e := conn.ExecContext(ctx, `DELETE FROM user_totp WHERE user_id = ?`, userID); e != nil {
			return e
		}
		if _, e := conn.ExecContext(ctx, `DELETE FROM auth_rate_limits WHERE scope_key LIKE ? OR scope_key LIKE ?`,
			"%:"+strings.ToLower(username), "%:"+strings.ToLower(userID)); e != nil {
			return e
		}
		if _, e := conn.ExecContext(ctx, `UPDATE users SET token_version = token_version + 1, updated_at_ms = ? WHERE id = ?`, nowMs, userID); e != nil {
			return e
		}
		if _, e := conn.ExecContext(ctx, `UPDATE sessions SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`, nowMs, userID); e != nil {
			return e
		}
		_, e := conn.ExecContext(ctx, `UPDATE personal_access_tokens SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`, nowMs, userID)
		return e
	})
	return userID, err
}

// GetPreferences returns user_preferences for userID.
func (s *Service) GetPreferences(ctx context.Context, userID string) (*PreferencesDTO, error) {
	var p PreferencesDTO
	var updatedMs int64
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT locale, appearance, material, palette, default_visibility, week_start_day, editor_mode, revision, updated_at_ms
		FROM user_preferences WHERE user_id = ?
	`, userID).Scan(&p.Locale, &p.Appearance, &p.Material, &p.Palette, &p.DefaultVisibility, &p.WeekStartDay, &p.EditorMode, &p.Revision, &updatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.DefaultVisibility = strings.ToLower(p.DefaultVisibility)
	p.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	return &p, nil
}

// UpdatePreferences updates user preferences with optimistic locking (409 REVISION_CONFLICT).
func (s *Service) UpdatePreferences(ctx context.Context, userID string, patch PreferencesPatch) (*PreferencesDTO, error) {
	current, err := s.GetPreferences(ctx, userID)
	if err != nil {
		return nil, err
	}
	next := *current
	nextVisUpper := strings.ToUpper(next.DefaultVisibility)
	if patch.Locale != nil {
		if *patch.Locale != "zh-Hans" && *patch.Locale != "en" {
			return nil, fmt.Errorf("%w: unsupported locale", ErrValidation)
		}
		next.Locale = *patch.Locale
	}
	if patch.Appearance != nil {
		switch *patch.Appearance {
		case "system", "light", "dark":
			next.Appearance = *patch.Appearance
		default:
			return nil, fmt.Errorf("%w: invalid appearance", ErrValidation)
		}
	}
	if patch.Material != nil {
		switch *patch.Material {
		case "glass", "solid":
			next.Material = *patch.Material
		default:
			return nil, fmt.Errorf("%w: invalid material", ErrValidation)
		}
	}
	if patch.Palette != nil {
		switch *patch.Palette {
		case "mokki", "ocean", "forest", "sakura", "sunset", "lavender", "midnight":
			next.Palette = *patch.Palette
		default:
			return nil, fmt.Errorf("%w: invalid palette", ErrValidation)
		}
	}
	if patch.DefaultVisibility != nil {
		v := strings.ToUpper(strings.TrimSpace(*patch.DefaultVisibility))
		switch v {
		case "PRIVATE", "PROTECTED", "PUBLIC":
			nextVisUpper = v
		default:
			return nil, fmt.Errorf("%w: invalid defaultVisibility", ErrValidation)
		}
	}
	if patch.WeekStartDay != nil {
		if *patch.WeekStartDay < 0 || *patch.WeekStartDay > 6 {
			return nil, fmt.Errorf("%w: weekStartDay must be 0..6", ErrValidation)
		}
		next.WeekStartDay = *patch.WeekStartDay
	}
	if patch.EditorMode != nil {
		switch *patch.EditorMode {
		case "split", "source", "preview":
			next.EditorMode = *patch.EditorMode
		default:
			return nil, fmt.Errorf("%w: invalid editorMode", ErrValidation)
		}
	}

	now := s.clock.Now()
	nowMs := now.UnixMilli()

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var curRev int64
		var curUpdatedMs int64
		var snap PreferencesDTO
		if e := conn.QueryRowContext(ctx, `
			SELECT locale, appearance, material, palette, default_visibility, week_start_day, editor_mode, revision, updated_at_ms
			FROM user_preferences WHERE user_id = ?
		`, userID).Scan(&snap.Locale, &snap.Appearance, &snap.Material, &snap.Palette, &snap.DefaultVisibility, &snap.WeekStartDay, &snap.EditorMode, &curRev, &curUpdatedMs); e != nil {
			return e
		}
		snap.DefaultVisibility = strings.ToLower(snap.DefaultVisibility)
		snap.Revision = curRev
		snap.UpdatedAt = time.UnixMilli(curUpdatedMs).UTC()

		if patch.ExpectedRevision > 0 && patch.ExpectedRevision != curRev {
			return &RevisionConflictError{
				EntityType:      "user_preference",
				EntityID:        userID,
				ExpectedRev:     patch.ExpectedRevision,
				ServerRev:       curRev,
				ServerUpdatedAt: snap.UpdatedAt,
				ServerSnapshot:  snap,
			}
		}

		res, e := conn.ExecContext(ctx, `
			UPDATE user_preferences
			SET locale = ?, appearance = ?, material = ?, palette = ?, default_visibility = ?, week_start_day = ?, editor_mode = ?, revision = revision + 1, updated_at_ms = ?
			WHERE user_id = ? AND revision = ?
		`, next.Locale, next.Appearance, next.Material, next.Palette, nextVisUpper, next.WeekStartDay, next.EditorMode, nowMs, userID, curRev)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrRevisionConflict
		}
		_, e = conn.ExecContext(ctx, `
			INSERT INTO sync_change_log (owner_id, entity_type, entity_id, op, revision, occurred_at_ms)
			VALUES (?, 'user_preference', ?, 'UPSERT', ?, ?)
		`, userID, userID, curRev+1, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	return s.GetPreferences(ctx, userID)
}

// --- internal helpers ---

type userRow struct {
	id           string
	username     string
	role         string
	status       string
	displayName  string
	email        string
	bio          string
	passwordHash string
	passwordAlgo string
	tokenVersion int64
	createdAtMs  int64
	updatedAtMs  int64
}

func (s *Service) loadUserByUsername(ctx context.Context, username string) (*userRow, error) {
	var u userRow
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, username, role, status, display_name, email, bio, password_hash, password_algo, token_version, created_at_ms, updated_at_ms
		FROM users WHERE username = ?
	`, username).Scan(&u.id, &u.username, &u.role, &u.status, &u.displayName, &u.email, &u.bio, &u.passwordHash, &u.passwordAlgo, &u.tokenVersion, &u.createdAtMs, &u.updatedAtMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Service) loadUserByID(ctx context.Context, id string) (*userRow, error) {
	var u userRow
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, username, role, status, display_name, email, bio, password_hash, password_algo, token_version, created_at_ms, updated_at_ms
		FROM users WHERE id = ?
	`, id).Scan(&u.id, &u.username, &u.role, &u.status, &u.displayName, &u.email, &u.bio, &u.passwordHash, &u.passwordAlgo, &u.tokenVersion, &u.createdAtMs, &u.updatedAtMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Service) toUserDTO(ctx context.Context, u *userRow) (UserDTO, error) {
	tf, err := s.GetTwoFactorStatus(ctx, u.id)
	if err != nil {
		return UserDTO{}, err
	}
	return UserDTO{
		ID:                     u.id,
		Username:               u.username,
		Role:                   u.role,
		Status:                 u.status,
		DisplayName:            u.displayName,
		Email:                  u.email,
		Bio:                    u.bio,
		TwoFactorEnabled:       tf.Enabled,
		RecoveryCodesRemaining: tf.RecoveryCodesRemaining,
		CreatedAt:              time.UnixMilli(u.createdAtMs).UTC(),
		UpdatedAt:              time.UnixMilli(u.updatedAtMs).UTC(),
	}, nil
}

func (s *Service) issueSession(ctx context.Context, u *userRow, deviceName, clientType, clientIP, userAgent string) (*AuthTokensResult, error) {
	now := s.clock.Now()
	nowMs := now.UnixMilli()
	sessionID := NewUUIDv7()
	refreshPlain, err := GenerateOpaqueToken(RefreshTokenPrefix, 32)
	if err != nil {
		return nil, err
	}
	refreshHash := SHA256Hex(refreshPlain)
	refreshExp := now.Add(RefreshTokenTTL)

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, e := conn.ExecContext(ctx, `
			INSERT INTO sessions (id, user_id, refresh_token_hash, device_name, client_type, user_agent, ip_address, created_at_ms, last_seen_at_ms, expires_at_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, sessionID, u.id, refreshHash, truncateStr(strings.TrimSpace(deviceName), 128), sanitizeClientType(clientType), truncateStr(userAgent, 512), clientIP, nowMs, nowMs, refreshExp.UnixMilli())
		return e
	})
	if err != nil {
		return nil, err
	}

	accessToken, accessExp, err := GenerateAccessToken(s.keys.JWTSigningKey[:], u.id, u.role, sessionID, u.tokenVersion, now)
	if err != nil {
		return nil, err
	}
	dto, err := s.toUserDTO(ctx, u)
	if err != nil {
		return nil, err
	}
	return &AuthTokensResult{
		User:                  dto,
		AccessToken:           accessToken,
		AccessTokenExpiresAt:  accessExp,
		SessionID:             sessionID,
		RefreshToken:          refreshPlain,
		RefreshTokenExpiresAt: refreshExp,
	}, nil
}

func (s *Service) isTwoFactorEnabled(ctx context.Context, userID string) (bool, error) {
	var enabled int
	err := s.store.Reader().QueryRowContext(ctx, `SELECT enabled FROM user_totp WHERE user_id = ?`, userID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return enabled == 1, nil
}

// verifyAndConsumeTwoFactorCode checks TOTP (atomic SQL CAS WHERE last_used_step < ?) first,
// then falls back to atomic single-use recovery code consumption (S14 / TC-SEC-S14-B).
func (s *Service) verifyAndConsumeTwoFactorCode(ctx context.Context, userID, code string) (bool, error) {
	if code == "" {
		return false, nil
	}
	ok, err := s.verifyTOTPOnlyAtomic(ctx, userID, code)
	if err != nil || ok {
		return ok, err
	}
	return s.consumeRecoveryCodeAtomic(ctx, userID, code)
}

func (s *Service) verifyTOTPOnlyAtomic(ctx context.Context, userID, code string) (bool, error) {
	var nonce, ct []byte
	var enabled int
	err := s.store.Reader().QueryRowContext(ctx,
		`SELECT enabled, secret_nonce, secret_ciphertext FROM user_totp WHERE user_id = ?`, userID,
	).Scan(&enabled, &nonce, &ct)
	if errors.Is(err, sql.ErrNoRows) || enabled != 1 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secretBytes, err := mrypto.OpenAESGCM(s.keys.TOTPKey, []byte(totpAADPrefix+userID), nonce, ct)
	if err != nil {
		return false, err
	}
	defer clear(secretBytes)

	matched, step := matchTOTPStep(string(secretBytes), code, s.clock.Now())
	if !matched {
		return false, nil
	}

	nowMs := s.clock.Now().UnixMilli()
	var accepted bool
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		// Atomic CAS anti-replay check (S14): strictly rejects same-window concurrent replay.
		res, e := conn.ExecContext(ctx, `
			UPDATE user_totp
			SET last_used_step = ?, updated_at_ms = ?
			WHERE user_id = ? AND enabled = 1 AND last_used_step < ?
		`, step, nowMs, userID, step)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		accepted = n == 1
		return nil
	})
	return accepted, err
}

func (s *Service) consumeRecoveryCodeAtomic(ctx context.Context, userID, code string) (bool, error) {
	normalized := strings.ToLower(strings.TrimSpace(code))
	candidateHash := SHA256Hex(normalized)
	nowMs := s.clock.Now().UnixMilli()

	var accepted bool
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		rows, e := conn.QueryContext(ctx,
			`SELECT id, code_hash FROM user_recovery_codes WHERE user_id = ? AND used_at_ms IS NULL`, userID,
		)
		if e != nil {
			return e
		}
		var matchedID string
		for rows.Next() {
			var id, storedHash string
			if scanErr := rows.Scan(&id, &storedHash); scanErr != nil {
				_ = rows.Close()
				return scanErr
			}
			if subtle.ConstantTimeCompare([]byte(candidateHash), []byte(storedHash)) == 1 && matchedID == "" {
				matchedID = id
			}
		}
		_ = rows.Close()
		if matchedID == "" {
			return nil
		}
		res, e := conn.ExecContext(ctx,
			`UPDATE user_recovery_codes SET used_at_ms = ? WHERE id = ? AND used_at_ms IS NULL`,
			nowMs, matchedID,
		)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		accepted = n == 1
		return nil
	})
	return accepted, err
}

func matchTOTPStep(secret, code string, at time.Time) (bool, int64) {
	if len(code) != 6 {
		return false, 0
	}
	baseStep := at.Unix() / 30
	opts := totp.ValidateOpts{
		Period:    30,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	}
	// Check skew window [-1, 0, +1] and return the exact matching step.
	for _, delta := range []int64{-1, 0, 1} {
		step := baseStep + delta
		if step < 0 {
			continue
		}
		expected, err := totp.GenerateCodeCustom(secret, time.Unix(step*30, 0).UTC(), opts)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(expected)) == 1 {
			return true, step
		}
	}
	return false, 0
}

func generateRecoveryCodes(n int) (plain []string, hashes []string, err error) {
	plain = make([]string, 0, n)
	hashes = make([]string, 0, n)
	for range n {
		buf := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, err
		}
		raw := hex.EncodeToString(buf)
		code := raw[:5] + "-" + raw[5:10] + "-" + raw[10:15] + "-" + raw[15:]
		plain = append(plain, code)
		hashes = append(hashes, SHA256Hex(code))
	}
	return plain, hashes, nil
}

func (s *Service) isChallengeConsumed(jti string, now time.Time) bool {
	s.usedChallengesMu.Lock()
	defer s.usedChallengesMu.Unlock()
	for k, exp := range s.usedChallenges {
		if exp.Before(now) {
			delete(s.usedChallenges, k)
		}
	}
	_, used := s.usedChallenges[jti]
	return used
}

func (s *Service) consumeChallenge(jti string, exp time.Time) {
	s.usedChallengesMu.Lock()
	defer s.usedChallengesMu.Unlock()
	s.usedChallenges[jti] = exp
}
