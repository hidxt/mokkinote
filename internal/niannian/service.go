package niannian

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

type Service struct {
	store       *db.Store
	ai          *ai.Service
	attachments *attachments.Service
	notes       *notes.Service
	hub         *msync.Hub
	clock       func() time.Time

	chatMu sync.Mutex
	chats  map[chatKey]*chatLock
}

func NewService(store *db.Store, aiService *ai.Service, attachmentService *attachments.Service, noteService *notes.Service, hub *msync.Hub, clock func() time.Time) *Service {
	if clock == nil {
		clock = time.Now
	}
	if noteService == nil {
		noteService = notes.NewService(store, nil, nil, nil)
	}
	return &Service{
		store: store, ai: aiService, attachments: attachmentService, notes: noteService,
		hub: hub, clock: clock, chats: make(map[chatKey]*chatLock),
	}
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type rowScanner interface{ Scan(...any) error }

func (s *Service) GetSettings(ctx context.Context, userID string) (*Settings, error) {
	prefs, err := readSettings(ctx, s.store.Reader(), userID)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
			if err := s.ensureSettings(ctx, conn, userID); err != nil {
				return err
			}
			prefs, err = readSettings(ctx, conn, userID)
			return err
		})
	}
	if err != nil {
		return nil, err
	}
	return s.settingsAvailability(ctx, prefs)
}

func (s *Service) UpdateSettings(ctx context.Context, userID string, req UpdateSettingsRequest) (*Settings, error) {
	var prefs *Settings
	err := s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if err := s.ensureSettings(ctx, conn, userID); err != nil {
			return err
		}
		var err error
		prefs, err = readSettings(ctx, conn, userID)
		if err != nil {
			return err
		}
		applyPatch(&prefs.CompanionName, req.CompanionName)
		applyPatch(&prefs.PersonaPrompt, req.PersonaPrompt)
		applyPatch(&prefs.AutoExtractMemories, req.AutoExtractMemories)
		applyPatch(&prefs.ParticleDensity, req.ParticleDensity)
		prefs.CompanionName = strings.TrimSpace(prefs.CompanionName)
		if prefs.CompanionName == "" || utf8.RuneCountInString(prefs.CompanionName) > 80 {
			return fmt.Errorf("%w: companion name must contain 1 to 80 characters", ErrValidation)
		}
		if utf8.RuneCountInString(prefs.PersonaPrompt) > 4000 {
			return fmt.Errorf("%w: persona prompt exceeds 4000 characters", ErrValidation)
		}
		switch prefs.ParticleDensity {
		case "low", "medium", "high":
		default:
			return fmt.Errorf("%w: invalid particle density", ErrValidation)
		}
		prefs.UpdatedAt = s.clock().UTC().Truncate(time.Millisecond)
		_, err = conn.ExecContext(ctx, `UPDATE niannian_settings SET companion_name = ?, persona_prompt = ?,
			auto_extract_memories = ?, particle_density = ?, updated_at_ms = ? WHERE user_id = ?`,
			prefs.CompanionName, prefs.PersonaPrompt, prefs.AutoExtractMemories, prefs.ParticleDensity,
			prefs.UpdatedAt.UnixMilli(), userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.settingsAvailability(ctx, prefs)
}

func (s *Service) settingsAvailability(ctx context.Context, prefs *Settings) (*Settings, error) {
	if s.ai != nil {
		var err error
		prefs.AIConfigured, prefs.STTConfigured, err = s.ai.Configured(ctx)
		if err != nil {
			return nil, err
		}
	}
	return prefs, nil
}

func (s *Service) ensureSettings(ctx context.Context, conn *sql.Conn, userID string) error {
	_, err := conn.ExecContext(ctx, `INSERT INTO niannian_settings (user_id, updated_at_ms)
		VALUES (?, ?) ON CONFLICT(user_id) DO NOTHING`, userID, s.clock().UnixMilli())
	return err
}

func readSettings(ctx context.Context, q queryer, userID string) (*Settings, error) {
	var prefs Settings
	var updated int64
	err := q.QueryRowContext(ctx, `SELECT companion_name, persona_prompt, auto_extract_memories, particle_density, updated_at_ms
		FROM niannian_settings WHERE user_id = ?`, userID).Scan(&prefs.CompanionName, &prefs.PersonaPrompt,
		&prefs.AutoExtractMemories, &prefs.ParticleDensity, &updated)
	prefs.UpdatedAt = time.UnixMilli(updated).UTC()
	return &prefs, err
}

func (s *Service) TranscribeAudio(ctx context.Context, userID, filename, mimeType string, audioBytes []byte) (*ai.Transcription, error) {
	return s.TranscribeAudioWithLanguage(ctx, userID, filename, mimeType, "", audioBytes)
}

func (s *Service) TranscribeAudioWithLanguage(ctx context.Context, userID, filename, mimeType, language string, audioBytes []byte) (*ai.Transcription, error) {
	if userID == "" {
		return nil, ErrNotFound
	}
	if s.ai == nil {
		return nil, ai.ErrSTTNotConfigured
	}
	return s.ai.TranscribeWithLanguage(ctx, filename, mimeType, language, audioBytes)
}

func applyPatch[T any](value *T, patch *T) {
	if patch != nil {
		*value = *patch
	}
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func requireChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func excerpt(text string, limit int) string {
	text = strings.TrimSpace(text)
	count := 0
	for offset := range text {
		if count == limit {
			return text[:offset]
		}
		count++
	}
	return text
}
