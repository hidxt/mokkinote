package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

var ErrAlreadyExists = errors.New("resource already exists")

// AdminUserDTO represents GET/POST/PATCH /api/v1/admin/users items.
type AdminUserDTO struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	Role        string    `json:"role"`
	Status      string    `json:"status"`
	DisplayName string    `json:"displayName"`
	Email       string    `json:"email"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// CreateUser creates a new user account (admin-only).
func (s *Service) CreateUser(ctx context.Context, username, displayName, email, role, password string) (*AdminUserDTO, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) {
		return nil, ErrInvalidUsername
	}
	if err := mrypto.ValidatePasswordPolicy(password); err != nil {
		return nil, err
	}
	role = strings.ToUpper(strings.TrimSpace(role))
	if role == "" {
		role = "USER"
	}
	if role != "ADMIN" && role != "USER" {
		return nil, fmt.Errorf("%w: role must be ADMIN or USER", ErrValidation)
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	email = strings.TrimSpace(email)

	hash, err := mrypto.HashPassword(password)
	if err != nil {
		return nil, err
	}

	id := NewUUIDv7()
	now := s.clock.Now()
	nowMs := now.UnixMilli()

	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var exists int
		if e := conn.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE username = ?`, username).Scan(&exists); e != nil {
			return e
		}
		if exists > 0 {
			return ErrAlreadyExists
		}
		if _, e := conn.ExecContext(ctx, `
			INSERT INTO users (id, username, role, status, display_name, email, bio, password_hash, password_algo, token_version, created_at_ms, updated_at_ms)
			VALUES (?, ?, ?, 'ACTIVE', ?, ?, '', ?, 'argon2id', 1, ?, ?)
		`, id, username, role, displayName, email, hash, nowMs, nowMs); e != nil {
			return e
		}
		_, e := conn.ExecContext(ctx, `
			INSERT INTO user_preferences (user_id, locale, appearance, material, palette, default_visibility, week_start_day, editor_mode, extra_json, revision, updated_at_ms)
			VALUES (?, 'zh-Hans', 'system', 'glass', 'mokki', 'PRIVATE', 1, 'split', '{}', 1, ?)
		`, id, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	return &AdminUserDTO{
		ID:          id,
		Username:    username,
		Role:        role,
		Status:      "ACTIVE",
		DisplayName: displayName,
		Email:       email,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

// ListUsers returns all users ordered by creation time.
func (s *Service) ListUsers(ctx context.Context) ([]AdminUserDTO, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `
		SELECT id, username, role, status, display_name, email, created_at_ms, updated_at_ms
		FROM users ORDER BY created_at_ms ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AdminUserDTO, 0)
	for rows.Next() {
		var u AdminUserDTO
		var createdMs, updatedMs int64
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.DisplayName, &u.Email, &createdMs, &updatedMs); err != nil {
			return nil, err
		}
		u.CreatedAt = time.UnixMilli(createdMs).UTC()
		u.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetAdminUser returns a single user's admin summary.
func (s *Service) GetAdminUser(ctx context.Context, userID string) (*AdminUserDTO, error) {
	var u AdminUserDTO
	var createdMs, updatedMs int64
	err := s.store.Reader().QueryRowContext(ctx, `
		SELECT id, username, role, status, display_name, email, created_at_ms, updated_at_ms
		FROM users WHERE id = ?
	`, userID).Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.DisplayName, &u.Email, &createdMs, &updatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = time.UnixMilli(createdMs).UTC()
	u.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	return &u, nil
}

// UpdateAdminUser updates role, status, displayName, or resets password (revoking active sessions).
func (s *Service) UpdateAdminUser(ctx context.Context, userID string, role, status, displayName, newPassword *string) (*AdminUserDTO, error) {
	cur, err := s.GetAdminUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	nextRole := cur.Role
	nextStatus := cur.Status
	nextDisplay := cur.DisplayName
	var newHash string

	if role != nil {
		r := strings.ToUpper(strings.TrimSpace(*role))
		if r != "ADMIN" && r != "USER" {
			return nil, fmt.Errorf("%w: invalid role", ErrValidation)
		}
		nextRole = r
	}
	if status != nil {
		st := strings.ToUpper(strings.TrimSpace(*status))
		if st != "ACTIVE" && st != "LOCKED" && st != "ARCHIVED" {
			return nil, fmt.Errorf("%w: invalid status", ErrValidation)
		}
		nextStatus = st
	}
	if displayName != nil {
		nextDisplay = strings.TrimSpace(*displayName)
	}
	if newPassword != nil && *newPassword != "" {
		if err := mrypto.ValidatePasswordPolicy(*newPassword); err != nil {
			return nil, err
		}
		h, err := mrypto.HashPassword(*newPassword)
		if err != nil {
			return nil, err
		}
		newHash = h
	}

	nowMs := s.clock.Now().UnixMilli()
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if newHash != "" {
			if _, e := conn.ExecContext(ctx, `
				UPDATE users
				SET role = ?, status = ?, display_name = ?, password_hash = ?, password_algo = 'argon2id', token_version = token_version + 1, updated_at_ms = ?
				WHERE id = ?
			`, nextRole, nextStatus, nextDisplay, newHash, nowMs, userID); e != nil {
				return e
			}
		} else {
			if _, e := conn.ExecContext(ctx, `
				UPDATE users SET role = ?, status = ?, display_name = ?, updated_at_ms = ? WHERE id = ?
			`, nextRole, nextStatus, nextDisplay, nowMs, userID); e != nil {
				return e
			}
		}
		if newHash != "" || nextStatus != "ACTIVE" {
			_, _ = conn.ExecContext(ctx, `UPDATE sessions SET revoked_at_ms = ? WHERE user_id = ? AND revoked_at_ms IS NULL`, nowMs, userID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetAdminUser(ctx, userID)
}
