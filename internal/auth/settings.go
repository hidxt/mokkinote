package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

// AdminSettingsDTO represents GET/PATCH /api/v1/admin/settings (excludes additionalScript per DEC-009).
type AdminSettingsDTO struct {
	SiteTitle                 string   `json:"siteTitle"`
	SiteDescription           string   `json:"siteDescription"`
	InstanceTimezone          string   `json:"instanceTimezone"`
	MaxUploadSizeMB           int      `json:"maxUploadSizeMb"`
	DefaultContentLengthLimit int      `json:"defaultContentLengthLimit"`
	DefaultReactions          []string `json:"defaultReactions"`
}

// AdminSettingsPatch represents PATCH /api/v1/admin/settings.
type AdminSettingsPatch struct {
	SiteTitle                 *string  `json:"siteTitle"`
	SiteDescription           *string  `json:"siteDescription"`
	InstanceTimezone          *string  `json:"instanceTimezone"`
	MaxUploadSizeMB           *int     `json:"maxUploadSizeMb"`
	DefaultContentLengthLimit *int     `json:"defaultContentLengthLimit"`
	DefaultReactions          []string `json:"defaultReactions"`
}

// VerifyUserPassword checks a plaintext password against the user's Argon2id hash.
func (s *Service) VerifyUserPassword(ctx context.Context, userID, password string) error {
	u, err := s.loadUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil || u.status != "ACTIVE" || u.passwordAlgo != "argon2id" {
		return ErrInvalidCredentials
	}
	ok, err := mrypto.VerifyPassword(password, u.passwordHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	return nil
}

// GetInstanceTimezone returns the active configured IANA timezone for the instance.
func (s *Service) GetInstanceTimezone(ctx context.Context) string {
	var raw string
	if err := s.store.Reader().QueryRowContext(ctx,
		`SELECT value_json FROM instance_settings WHERE key = 'timezone'`,
	).Scan(&raw); err == nil && raw != "" {
		var tz struct {
			IANA string `json:"iana"`
		}
		if json.Unmarshal([]byte(raw), &tz) == nil && config.ValidateTimezone(tz.IANA) == nil {
			return tz.IANA
		}
	}
	if s.cfg != nil && config.ValidateTimezone(s.cfg.DefaultTZ) == nil {
		return s.cfg.DefaultTZ
	}
	return "UTC"
}

// GetAdminSettings reads consolidated instance settings for administrators.
func (s *Service) GetAdminSettings(ctx context.Context) (*AdminSettingsDTO, error) {
	dto := &AdminSettingsDTO{
		SiteTitle:                 "MokkiNote",
		SiteDescription:           "",
		InstanceTimezone:          s.GetInstanceTimezone(ctx),
		MaxUploadSizeMB:           30,
		DefaultContentLengthLimit: 65536,
		DefaultReactions:          []string{"👍", "👎", "❤️", "🎉", "😄", "😕", "😢", "😡"},
	}

	rows, err := s.store.Reader().QueryContext(ctx,
		`SELECT key, value_json FROM instance_settings WHERE key IN ('site_profile', 'timezone', 'attachment_policy', 'note_policy')`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		switch k {
		case "site_profile":
			var p struct {
				Title       string `json:"title"`
				Description string `json:"description"`
			}
			if json.Unmarshal([]byte(v), &p) == nil {
				if p.Title != "" {
					dto.SiteTitle = p.Title
				}
				dto.SiteDescription = p.Description
			}
		case "timezone":
			var tz struct {
				IANA string `json:"iana"`
			}
			if json.Unmarshal([]byte(v), &tz) == nil && tz.IANA != "" {
				dto.InstanceTimezone = tz.IANA
			}
		case "attachment_policy":
			var ap struct {
				UploadLimitBytes int64 `json:"upload_limit_bytes"`
			}
			if json.Unmarshal([]byte(v), &ap) == nil && ap.UploadLimitBytes > 0 {
				dto.MaxUploadSizeMB = int(ap.UploadLimitBytes / (1024 * 1024))
				if dto.MaxUploadSizeMB < 1 {
					dto.MaxUploadSizeMB = 1
				}
			}
		case "note_policy":
			var np struct {
				MaxContentBytes int      `json:"max_content_bytes"`
				Reactions       []string `json:"reactions"`
			}
			if json.Unmarshal([]byte(v), &np) == nil {
				if np.MaxContentBytes >= 1024 {
					dto.DefaultContentLengthLimit = np.MaxContentBytes
				}
				if len(np.Reactions) > 0 {
					dto.DefaultReactions = np.Reactions
				}
			}
		}
	}
	return dto, rows.Err()
}

// UpdateAdminSettings validates and updates instance settings atomically.
func (s *Service) UpdateAdminSettings(ctx context.Context, adminUserID string, patch AdminSettingsPatch) (*AdminSettingsDTO, error) {
	cur, err := s.GetAdminSettings(ctx)
	if err != nil {
		return nil, err
	}
	next := *cur

	if patch.SiteTitle != nil {
		t := strings.TrimSpace(*patch.SiteTitle)
		if t == "" || len([]rune(t)) > 120 {
			return nil, fmt.Errorf("%w: siteTitle must be 1..120 characters", ErrValidation)
		}
		next.SiteTitle = t
	}
	if patch.SiteDescription != nil {
		d := strings.TrimSpace(*patch.SiteDescription)
		if len([]rune(d)) > 500 {
			return nil, fmt.Errorf("%w: siteDescription exceeds 500 characters", ErrValidation)
		}
		next.SiteDescription = d
	}
	if patch.InstanceTimezone != nil {
		tz := strings.TrimSpace(*patch.InstanceTimezone)
		if err := config.ValidateTimezone(tz); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		next.InstanceTimezone = tz
	}
	if patch.MaxUploadSizeMB != nil {
		if *patch.MaxUploadSizeMB < 1 || *patch.MaxUploadSizeMB > 2048 {
			return nil, fmt.Errorf("%w: maxUploadSizeMb must be between 1 and 2048", ErrValidation)
		}
		next.MaxUploadSizeMB = *patch.MaxUploadSizeMB
	}
	if patch.DefaultContentLengthLimit != nil {
		if *patch.DefaultContentLengthLimit < 1024 || *patch.DefaultContentLengthLimit > 1048576 {
			return nil, fmt.Errorf("%w: defaultContentLengthLimit must be between 1024 and 1048576", ErrValidation)
		}
		next.DefaultContentLengthLimit = *patch.DefaultContentLengthLimit
	}
	if patch.DefaultReactions != nil {
		if len(patch.DefaultReactions) == 0 || len(patch.DefaultReactions) > 32 {
			return nil, fmt.Errorf("%w: defaultReactions must contain 1..32 emojis", ErrValidation)
		}
		clean := make([]string, 0, len(patch.DefaultReactions))
		for _, r := range patch.DefaultReactions {
			r = strings.TrimSpace(r)
			if r != "" && len(r) <= 32 {
				clean = append(clean, r)
			}
		}
		if len(clean) == 0 {
			return nil, fmt.Errorf("%w: defaultReactions cannot be empty", ErrValidation)
		}
		next.DefaultReactions = clean
	}

	nowMs := s.clock.Now().UnixMilli()
	err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		upsert := func(key string, payload any) error {
			b, mErr := json.Marshal(payload)
			if mErr != nil {
				return mErr
			}
			_, e := conn.ExecContext(ctx, `
				INSERT INTO instance_settings (key, value_json, updated_by, updated_at_ms)
				VALUES (?, ?, ?, ?)
				ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_by = excluded.updated_by, updated_at_ms = excluded.updated_at_ms
			`, key, string(b), adminUserID, nowMs)
			return e
		}

		if err := upsert("site_profile", map[string]any{
			"title":       next.SiteTitle,
			"description": next.SiteDescription,
			"locale":      "zh-Hans",
		}); err != nil {
			return err
		}
		if err := upsert("timezone", map[string]any{
			"iana":       next.InstanceTimezone,
			"configured": true,
		}); err != nil {
			return err
		}

		// Preserve existing encryption_enabled & active_key_version when updating upload_limit_bytes.
		attPolicy := map[string]any{
			"encryption_enabled": false,
			"active_key_version": s.keys.ActiveAttachKeyVer,
			"upload_limit_bytes": int64(next.MaxUploadSizeMB) * 1024 * 1024,
			"chunk_size_bytes":   65536,
		}
		var existingAP string
		if conn.QueryRowContext(ctx, `SELECT value_json FROM instance_settings WHERE key = 'attachment_policy'`).Scan(&existingAP) == nil && existingAP != "" {
			_ = json.Unmarshal([]byte(existingAP), &attPolicy)
			attPolicy["upload_limit_bytes"] = int64(next.MaxUploadSizeMB) * 1024 * 1024
		}
		if err := upsert("attachment_policy", attPolicy); err != nil {
			return err
		}

		if err := upsert("note_policy", map[string]any{
			"max_content_bytes":  next.DefaultContentLengthLimit,
			"default_visibility": "PRIVATE",
			"reactions":          next.DefaultReactions,
		}); err != nil {
			return err
		}

		_, e := conn.ExecContext(ctx, `
			INSERT INTO sync_change_log (owner_id, entity_type, entity_id, op, revision, occurred_at_ms)
			VALUES (?, 'user_preference', 'instance_settings', 'UPSERT', 1, ?)
		`, adminUserID, nowMs)
		return e
	})
	if err != nil {
		return nil, err
	}
	return s.GetAdminSettings(ctx)
}
