package ai

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

const (
	OpenAICompatible = "openai_compatible"
	Anthropic        = "anthropic"
	Gemini           = "gemini"
)

type Provider struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	ProviderType string    `json:"providerType"`
	BaseURL      string    `json:"baseUrl"`
	APIKeyHint   string    `json:"apiKeyHint"`
	ChatModel    string    `json:"chatModel"`
	VisionModel  string    `json:"visionModel"`
	STTModel     string    `json:"sttModel"`
	Enabled      bool      `json:"enabled"`
	IsDefault    bool      `json:"isDefault"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type CreateProviderRequest struct {
	Name         string `json:"name"`
	ProviderType string `json:"providerType"`
	BaseURL      string `json:"baseUrl"`
	APIKey       string `json:"apiKey"`
	ChatModel    string `json:"chatModel"`
	VisionModel  string `json:"visionModel"`
	STTModel     string `json:"sttModel"`
	Enabled      *bool  `json:"enabled"`
	IsDefault    bool   `json:"isDefault"`
}

type UpdateProviderRequest struct {
	Name         *string `json:"name"`
	ProviderType *string `json:"providerType"`
	BaseURL      *string `json:"baseUrl"`
	APIKey       *string `json:"apiKey"`
	ChatModel    *string `json:"chatModel"`
	VisionModel  *string `json:"visionModel"`
	STTModel     *string `json:"sttModel"`
	Enabled      *bool   `json:"enabled"`
	IsDefault    *bool   `json:"isDefault"`
}

type Service struct {
	store         *db.Store
	keys          *mrypto.UnlockedKeys
	client        *http.Client
	allowLoopback bool
}

func NewService(store *db.Store, keys *mrypto.UnlockedKeys, allowLoopbackForTest bool) *Service {
	return &Service{store, keys, NewSafeHTTPClient(90*time.Second, allowLoopbackForTest), allowLoopbackForTest}
}

type storedProvider struct {
	Provider
	version    int
	nonce      []byte
	ciphertext []byte
}

const providerColumns = `id, name, provider_type, base_url, api_key_hint, chat_model,
	vision_model, stt_model, enabled, is_default, created_at_ms, updated_at_ms`
const providerOrder = ` ORDER BY is_default DESC, updated_at_ms DESC, id DESC`

type rowScanner interface{ Scan(...any) error }
type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanProvider(row rowScanner, withKey bool) (storedProvider, error) {
	var p storedProvider
	var created, updated int64
	dest := []any{&p.ID, &p.Name, &p.ProviderType, &p.BaseURL, &p.APIKeyHint, &p.ChatModel,
		&p.VisionModel, &p.STTModel, &p.Enabled, &p.IsDefault, &created, &updated}
	if withKey {
		dest = append(dest, &p.version, &p.nonce, &p.ciphertext)
	}
	err := row.Scan(dest...)
	p.CreatedAt, p.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return p, err
}

func readProvider(ctx context.Context, q queryRower, where string, withKey bool, args ...any) (storedProvider, error) {
	columns := providerColumns
	if withKey {
		columns += `, api_key_version, api_key_nonce, api_key_ciphertext`
	}
	return scanProvider(q.QueryRowContext(ctx, `SELECT `+columns+` FROM ai_providers WHERE `+where, args...), withKey)
}

func (s *Service) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.store.Reader().QueryContext(ctx, `SELECT `+providerColumns+` FROM ai_providers`+providerOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Provider, 0)
	for rows.Next() {
		p, err := scanProvider(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, p.Provider)
	}
	return items, rows.Err()
}

func (s *Service) GetProvider(ctx context.Context, id string) (*Provider, error) {
	p, err := readProvider(ctx, s.store.Reader(), `id = ?`, false, id)
	return providerResult(p, err, auth.ErrNotFound)
}

func (s *Service) GetDefaultEnabledProvider(ctx context.Context) (*Provider, error) {
	p, err := readProvider(ctx, s.store.Reader(), `enabled = 1`+providerOrder+` LIMIT 1`, false)
	return providerResult(p, err, ErrAINotConfigured)
}

func providerResult(p storedProvider, err, missing error) (*Provider, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	return &p.Provider, nil
}

// Configured reports model availability without making any network requests.
func (s *Service) Configured(ctx context.Context) (chat, stt bool, err error) {
	err = s.store.Reader().QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM ai_providers WHERE enabled = 1 AND (chat_model <> '' OR vision_model <> '')),
		EXISTS(SELECT 1 FROM ai_providers WHERE enabled = 1 AND stt_model <> '')`).Scan(&chat, &stt)
	return
}

func (s *Service) CreateProvider(ctx context.Context, creatorID string, req CreateProviderRequest) (*Provider, error) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	p := storedProvider{Provider: Provider{
		ID: auth.NewUUIDv7(), Name: req.Name, ProviderType: req.ProviderType, BaseURL: req.BaseURL,
		ChatModel: req.ChatModel, VisionModel: req.VisionModel, STTModel: req.STTModel,
		Enabled: req.Enabled == nil || *req.Enabled, IsDefault: req.IsDefault, CreatedAt: now, UpdatedAt: now,
	}, version: 1}
	if err := s.validateProvider(&p.Provider); err != nil {
		return nil, err
	}
	if err := s.setAPIKey(&p, req.APIKey); err != nil {
		return nil, err
	}
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if err := clearPreviousDefault(ctx, conn, p); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO ai_providers (`+providerColumns+`,
			api_key_version, api_key_nonce, api_key_ciphertext, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Name, p.ProviderType, p.BaseURL, p.APIKeyHint, p.ChatModel, p.VisionModel, p.STTModel,
			p.Enabled, p.IsDefault, now.UnixMilli(), now.UnixMilli(), p.version, p.nonce, p.ciphertext, creatorID)
		return err
	})
	return providerResult(p, err, auth.ErrNotFound)
}

func (s *Service) UpdateProvider(ctx context.Context, id string, req UpdateProviderRequest) (*Provider, error) {
	var p storedProvider
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var err error
		p, err = readProvider(ctx, conn, `id = ?`, true, id)
		if err != nil {
			return err
		}
		applyPatch(&p.Name, req.Name)
		applyPatch(&p.ProviderType, req.ProviderType)
		applyPatch(&p.BaseURL, req.BaseURL)
		applyPatch(&p.ChatModel, req.ChatModel)
		applyPatch(&p.VisionModel, req.VisionModel)
		applyPatch(&p.STTModel, req.STTModel)
		applyPatch(&p.Enabled, req.Enabled)
		applyPatch(&p.IsDefault, req.IsDefault)
		if err := s.validateProvider(&p.Provider); err != nil {
			return err
		}
		if req.APIKey != nil {
			p.version++
			if err := s.setAPIKey(&p, *req.APIKey); err != nil {
				return err
			}
		}
		p.UpdatedAt = time.Now().UTC().Truncate(time.Millisecond)
		if err := clearPreviousDefault(ctx, conn, p); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `UPDATE ai_providers SET name = ?, provider_type = ?, base_url = ?,
			api_key_hint = ?, chat_model = ?, vision_model = ?, stt_model = ?, enabled = ?, is_default = ?,
			updated_at_ms = ?, api_key_version = ?, api_key_nonce = ?, api_key_ciphertext = ? WHERE id = ?`,
			p.Name, p.ProviderType, p.BaseURL, p.APIKeyHint, p.ChatModel, p.VisionModel, p.STTModel,
			p.Enabled, p.IsDefault, p.UpdatedAt.UnixMilli(), p.version, p.nonce, p.ciphertext, p.ID)
		return err
	})
	return providerResult(p, err, auth.ErrNotFound)
}

func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `DELETE FROM ai_providers WHERE id = ?`, id)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err == nil && count == 0 {
			return auth.ErrNotFound
		}
		return err
	})
}

func (s *Service) validateProvider(p *Provider) error {
	p.Name = strings.TrimSpace(p.Name)
	p.ChatModel = strings.TrimSpace(p.ChatModel)
	p.VisionModel = strings.TrimSpace(p.VisionModel)
	p.STTModel = strings.TrimSpace(p.STTModel)
	if p.Name == "" {
		return fmt.Errorf("%w: name is required", auth.ErrValidation)
	}
	switch p.ProviderType {
	case OpenAICompatible, Anthropic, Gemini:
	default:
		return fmt.Errorf("%w: invalid provider type", auth.ErrValidation)
	}
	target, err := url.Parse(strings.TrimSpace(p.BaseURL))
	if err != nil || target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return ErrSSRFBlocked
	}
	if err := validateTarget(target, s.allowLoopback); err != nil {
		return err
	}
	p.BaseURL = strings.TrimRight(target.String(), "/")
	return nil
}

func (s *Service) setAPIKey(p *storedProvider, raw string) error {
	if len(raw) > 4096 || strings.TrimSpace(raw) == "" || strings.IndexFunc(raw, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return fmt.Errorf("%w: invalid API key", auth.ErrValidation)
	}
	if s.keys == nil {
		return errors.New("AI provider encryption key unavailable")
	}
	plaintext := []byte(raw)
	defer clear(plaintext)
	var err error
	p.nonce, p.ciphertext, err = sealAPIKey(s.keys.KEKAttach, p.ID, p.version, plaintext)
	p.APIKeyHint = MaskAPIKey(raw)
	return err
}

func clearPreviousDefault(ctx context.Context, conn *sql.Conn, p storedProvider) error {
	if !p.IsDefault {
		return nil
	}
	_, err := conn.ExecContext(ctx, `UPDATE ai_providers SET is_default = 0, updated_at_ms = ?
		WHERE is_default = 1 AND id <> ?`, p.UpdatedAt.UnixMilli(), p.ID)
	return err
}

func applyPatch[T any](value *T, patch *T) {
	if patch != nil {
		*value = *patch
	}
}
