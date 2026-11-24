package niannian

import (
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

var (
	ErrNotFound            = auth.ErrNotFound
	ErrRevisionConflict    = auth.ErrRevisionConflict
	ErrValidation          = auth.ErrValidation
	ErrIdempotencyConflict = msync.ErrIdempotencyConflict
)

type Settings struct {
	CompanionName       string    `json:"companionName"`
	PersonaPrompt       string    `json:"personaPrompt"`
	AutoExtractMemories bool      `json:"autoExtractMemories"`
	ParticleDensity     string    `json:"particleDensity"`
	AIConfigured        bool      `json:"aiConfigured"`
	STTConfigured       bool      `json:"sttConfigured"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type UpdateSettingsRequest struct {
	CompanionName       *string `json:"companionName"`
	PersonaPrompt       *string `json:"personaPrompt"`
	AutoExtractMemories *bool   `json:"autoExtractMemories"`
	ParticleDensity     *string `json:"particleDensity"`
}

type MomentSummary struct {
	ID                 string    `json:"id"`
	Title              string    `json:"title"`
	AttachmentID       *string   `json:"attachmentId"`
	AttachmentURL      *string   `json:"attachmentUrl"`
	MomentDate         string    `json:"momentDate"`
	Status             string    `json:"status"`
	DiaryTitle         string    `json:"diaryTitle"`
	DiaryExcerpt       string    `json:"diaryExcerpt"`
	LastMessageExcerpt string    `json:"lastMessageExcerpt"`
	MessageCount       int       `json:"messageCount"`
	SavedNoteID        *string   `json:"savedNoteId"`
	Revision           int64     `json:"revision"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

type Moment struct {
	MomentSummary
	DiaryContent  string    `json:"diaryContent"`
	DiaryRevision int64     `json:"diaryRevision"`
	Messages      []Message `json:"messages"`
}

type MomentList struct {
	Items      []MomentSummary `json:"items"`
	NextCursor *string         `json:"nextCursor"`
}

type CreateMomentRequest struct {
	AttachmentID         *string `json:"attachmentId"`
	Title                string  `json:"title"`
	MomentDate           string  `json:"momentDate"`
	TriggerPhotoGreeting *bool   `json:"triggerPhotoGreeting"`
}

type UpdateMomentRequest struct {
	ExpectedRevision int64   `json:"expectedRevision"`
	Title            *string `json:"title"`
	MomentDate       *string `json:"momentDate"`
	DiaryTitle       *string `json:"diaryTitle"`
	DiaryContent     *string `json:"diaryContent"`
}

type Message struct {
	ID              string    `json:"id"`
	MomentID        string    `json:"momentId"`
	Seq             int64     `json:"seq"`
	Role            string    `json:"role"`
	Content         string    `json:"content"`
	InputMode       string    `json:"inputMode"`
	ClientMessageID *string   `json:"clientMessageId"`
	CreatedAt       time.Time `json:"createdAt"`
}

type ChatRequest struct {
	Content         string  `json:"content"`
	InputMode       string  `json:"inputMode"`
	ClientMessageID *string `json:"clientMessageId"`
}

type ChatResult struct {
	UserMessage       Message  `json:"userMessage"`
	AssistantMessage  Message  `json:"assistantMessage"`
	ExtractedMemories []Memory `json:"extractedMemories"`
}

type Memory struct {
	ID                string    `json:"id"`
	Content           string    `json:"content"`
	SourceType        string    `json:"sourceType"`
	SourceMomentID    *string   `json:"sourceMomentId"`
	SourceMomentTitle *string   `json:"sourceMomentTitle"`
	SourceMomentDate  *string   `json:"sourceMomentDate"`
	SourceQuote       string    `json:"sourceQuote"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type Diary struct {
	MomentID      string `json:"momentId"`
	DiaryTitle    string `json:"diaryTitle"`
	DiaryContent  string `json:"diaryContent"`
	DiaryRevision int64  `json:"diaryRevision"`
	Status        string `json:"status"`
	Revision      int64  `json:"revision"`
}

type SaveDiaryResult struct {
	NoteID       string         `json:"noteId"`
	Moment       *Moment        `json:"moment"`
	Note         *notes.NoteDTO `json:"note"`
	AlreadySaved bool           `json:"alreadySaved"`
}
