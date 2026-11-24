package ai

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
)

var (
	ErrAINotConfigured  = errors.New("AI chat is not configured")
	ErrSTTNotConfigured = errors.New("speech transcription is not configured")
	ErrAIUpstream       = errors.New("AI upstream request failed")
)

const maxResponseBytes = 1 << 20

type Image struct {
	MIMEType string
	Data     []byte
}

type Message struct {
	Role  string
	Text  string
	Image *Image
}

type ChatRequest struct {
	System   string
	Messages []Message
}

type Transcription struct {
	Text     string  `json:"text"`
	Language *string `json:"language"`
}

type TestProviderResult struct {
	OK              bool   `json:"ok"`
	LatencyMs       int64  `json:"latencyMs"`
	CheckedEndpoint string `json:"checkedEndpoint"`
}

func (s *Service) SupportsVision(ctx context.Context) (bool, error) {
	var ok bool
	err := s.store.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_providers
		WHERE enabled = 1 AND vision_model <> '')`).Scan(&ok)
	return ok, err
}

// StreamChat sends text or image turns through an enabled provider, preferring the
// default among providers with the requested capability.
func (s *Service) StreamChat(ctx context.Context, req ChatRequest, onDelta func(string) error) error {
	for _, message := range req.Messages {
		if message.Image == nil {
			continue
		}
		p, err := s.selectProvider(ctx, `vision_model <> ''`)
		if err == nil {
			return s.stream(ctx, p, p.VisionModel, true, req, onDelta)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		break
	}
	p, err := s.selectProvider(ctx, `(chat_model <> '' OR vision_model <> '')`)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAINotConfigured
	}
	if err != nil {
		return err
	}
	model := p.ChatModel
	if model == "" {
		model = p.VisionModel
	}
	return s.stream(ctx, p, model, false, req, onDelta)
}

func (s *Service) selectProvider(ctx context.Context, capability string) (storedProvider, error) {
	return readProvider(ctx, s.store.Reader(), `enabled = 1 AND `+capability+providerOrder+` LIMIT 1`, true)
}

// TestProvider probes the configured provider's authenticated models endpoint.
func (s *Service) TestProvider(ctx context.Context, id string) (*TestProviderResult, error) {
	p, err := readProvider(ctx, s.store.Reader(), `id = ?`, true, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		if _, err := s.GetDefaultEnabledProvider(ctx); err != nil {
			return nil, err
		}
	}
	secret, err := s.decrypt(p)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	const endpoint = "/models"
	started := time.Now()
	resp, err := s.send(ctx, p, secret, http.MethodGet, endpoint, "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return &TestProviderResult{OK: true, LatencyMs: time.Since(started).Milliseconds(), CheckedEndpoint: p.BaseURL + endpoint}, nil
}

func (s *Service) stream(ctx context.Context, p storedProvider, model string, vision bool, req ChatRequest, onDelta func(string) error) error {
	path, payload := chatPayload(p.ProviderType, model, vision, req)
	body, err := json.Marshal(payload)
	if err != nil {
		return ErrAIUpstream
	}
	secret, err := s.decrypt(p)
	if err != nil {
		return err
	}
	defer clear(secret)
	resp, err := s.send(ctx, p, secret, http.MethodPost, path, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	filter := streamRedactor{secret: string(secret), emit: onDelta}
	if err := readStream(ctx, resp.Body, p.ProviderType, filter.write); err != nil {
		return err
	}
	return filter.flush()
}

func chatPayload(providerType, model string, vision bool, req ChatRequest) (string, map[string]any) {
	turns := make([]map[string]any, 0, len(req.Messages)+1)
	payload := map[string]any{"model": model, "stream": true}
	path := "/chat/completions"
	switch providerType {
	case Anthropic:
		path = "/messages"
		payload["system"] = req.System
		payload["max_tokens"] = 2048
	case Gemini:
		path = "/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
		payload = make(map[string]any)
		if req.System != "" {
			payload["system_instruction"] = map[string]any{"parts": []map[string]any{{"text": req.System}}}
		}
	default:
		if req.System != "" {
			turns = append(turns, map[string]any{"role": "system", "content": req.System})
		}
	}
	for _, message := range req.Messages {
		role := message.Role
		image := message.Image
		hasImage := vision && image != nil && len(image.Data) != 0
		if providerType == OpenAICompatible && !hasImage {
			turns = append(turns, map[string]any{"role": role, "content": message.Text})
			continue
		}
		parts := make([]map[string]any, 0, 2)
		if message.Text != "" || !hasImage {
			text := map[string]any{"text": message.Text}
			if providerType != Gemini {
				text["type"] = "text"
			}
			parts = append(parts, text)
		}
		if hasImage {
			data := base64.StdEncoding.EncodeToString(image.Data)
			switch providerType {
			case Anthropic:
				parts = append(parts, map[string]any{"type": "image", "source": map[string]any{
					"type": "base64", "media_type": image.MIMEType, "data": data}})
			case Gemini:
				parts = append(parts, map[string]any{"inline_data": map[string]any{"mime_type": image.MIMEType, "data": data}})
			default:
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{
					"url": "data:" + image.MIMEType + ";base64," + data}})
			}
		}
		content := "content"
		if providerType == Gemini {
			content = "parts"
			if role == "assistant" {
				role = "model"
			}
		}
		turns = append(turns, map[string]any{"role": role, content: parts})
	}
	if providerType == Gemini {
		payload["contents"] = turns
	} else {
		payload["messages"] = turns
	}
	return path, payload
}

type streamFrame struct {
	Type    string          `json:"type"`
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Delta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content_block"`
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
}

func readStream(ctx context.Context, body io.Reader, providerType string, emit func(string) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), maxResponseBytes)
	var data strings.Builder
	finished, done := false, false
	outputBytes := 0
	process := func() error {
		if data.Len() == 0 {
			return nil
		}
		deltas, final, err := parseFrame(providerType, strings.TrimSpace(data.String()))
		data.Reset()
		if err != nil {
			return err
		}
		finished = finished || final
		for _, delta := range deltas {
			if delta == "" {
				continue
			}
			outputBytes += len(delta)
			if outputBytes > maxResponseBytes {
				return ErrAIUpstream
			}
			if err := emit(delta); err != nil {
				return err
			}
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			done = strings.TrimSpace(data.String()) == "[DONE]"
			if err := process(); err != nil {
				return err
			}
			if done || (finished && providerType != OpenAICompatible) {
				break
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			if data.Len()+len(value) >= maxResponseBytes {
				return ErrAIUpstream
			}
			data.WriteString(strings.TrimPrefix(value, " "))
			data.WriteByte('\n')
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanner.Err() != nil {
		return ErrAIUpstream
	}
	if err := process(); err != nil {
		return err
	}
	if !finished || outputBytes == 0 {
		return ErrAIUpstream
	}
	return nil
}

func parseFrame(providerType, data string) ([]string, bool, error) {
	if data == "[DONE]" {
		return nil, true, nil
	}
	var frame streamFrame
	if err := json.Unmarshal([]byte(data), &frame); err != nil ||
		frame.Type == "error" || (len(frame.Error) > 0 && string(frame.Error) != "null") {
		return nil, false, ErrAIUpstream
	}
	switch providerType {
	case Anthropic:
		switch {
		case frame.Type == "content_block_start" && frame.ContentBlock.Type == "text":
			return []string{frame.ContentBlock.Text}, false, nil
		case frame.Type == "content_block_delta" && frame.Delta.Type == "text_delta":
			return []string{frame.Delta.Text}, false, nil
		default:
			return nil, frame.Type == "message_stop", nil
		}
	case Gemini:
		if len(frame.Candidates) > 0 {
			candidate := frame.Candidates[0]
			var deltas []string
			for _, part := range candidate.Content.Parts {
				if !part.Thought {
					deltas = append(deltas, part.Text)
				}
			}
			return deltas, candidate.FinishReason != "" && candidate.FinishReason != "FINISH_REASON_UNSPECIFIED", nil
		}
	default:
		if len(frame.Choices) > 0 {
			return []string{frame.Choices[0].Delta.Content}, frame.Choices[0].FinishReason != "", nil
		}
	}
	return nil, false, nil
}

// streamRedactor retains a possible key prefix across SSE deltas.
type streamRedactor struct {
	secret  string
	pending string
	emit    func(string) error
}

func (r *streamRedactor) write(text string) error {
	if r.emit == nil {
		return nil
	}
	text = r.pending + text
	r.pending = ""
	var safe strings.Builder
	for r.secret != "" {
		before, after, found := strings.Cut(text, r.secret)
		if !found {
			break
		}
		safe.WriteString(before)
		safe.WriteString("[redacted]")
		text = after
	}
	for n := min(len(text), len(r.secret)-1); n > 0; n-- {
		if strings.HasSuffix(text, r.secret[:n]) {
			r.pending = text[len(text)-n:]
			text = text[:len(text)-n]
			break
		}
	}
	safe.WriteString(text)
	if safe.Len() == 0 {
		return nil
	}
	return r.emit(safe.String())
}

func (r *streamRedactor) flush() error {
	if r.pending == "" {
		return nil
	}
	return r.emit(r.pending)
}

func (s *Service) Transcribe(ctx context.Context, filename, mimeType string, audio []byte) (*Transcription, error) {
	return s.TranscribeWithLanguage(ctx, filename, mimeType, "", audio)
}

func (s *Service) TranscribeWithLanguage(ctx context.Context, filename, mimeType, language string, audio []byte) (*Transcription, error) {
	p, err := s.selectProvider(ctx, `stt_model <> ''`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSTTNotConfigured
	}
	if err != nil {
		return nil, err
	}
	if len(audio) == 0 {
		return nil, fmt.Errorf("%w: audio is required", auth.ErrValidation)
	}
	if len(audio) > 25<<20 {
		return nil, attachments.ErrPayloadTooLarge
	}
	filename, err = attachments.SanitizeFilename(filename)
	if err != nil {
		return nil, err
	}
	language = strings.TrimSpace(language)
	if len(language) > 32 || strings.IndexFunc(language, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return nil, fmt.Errorf("%w: invalid language parameter", auth.ErrValidation)
	}
	mediaType, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		mediaType = "application/octet-stream"
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("model", p.STTModel); err != nil {
		return nil, err
	}
	if language != "" {
		if err := form.WriteField("language", language); err != nil {
			return nil, err
		}
	}
	header := textproto.MIMEHeader{"Content-Type": {mediaType}, "Content-Disposition": {
		mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": filename}),
	}}
	part, err := form.CreatePart(header)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(audio); err != nil {
		return nil, err
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	secret, err := s.decrypt(p)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	// Whisper-compatible transcription expects bearer authentication.
	p.ProviderType = OpenAICompatible
	resp, err := s.send(ctx, p, secret, http.MethodPost, "/audio/transcriptions", form.FormDataContentType(), &body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var result struct {
		Text     *string `json:"text"`
		Language *string `json:"language"`
	}
	if err != nil || len(data) > maxResponseBytes || json.Unmarshal(data, &result) != nil || result.Text == nil {
		return nil, ErrAIUpstream
	}
	if result.Language != nil {
		*result.Language = strings.ReplaceAll(*result.Language, string(secret), "[redacted]")
	}
	return &Transcription{Text: strings.ReplaceAll(*result.Text, string(secret), "[redacted]"), Language: result.Language}, nil
}

func (s *Service) decrypt(p storedProvider) ([]byte, error) {
	if s.keys == nil {
		return nil, ErrAIUpstream
	}
	secret, err := openAPIKey(s.keys.KEKAttach, p.ID, p.version, p.nonce, p.ciphertext)
	if err != nil || len(secret) == 0 {
		return nil, ErrAIUpstream
	}
	return secret, nil
}

func (s *Service) send(ctx context.Context, p storedProvider, secret []byte, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(p.BaseURL, "/")+path, body)
	if err != nil {
		return nil, ErrAIUpstream
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	switch p.ProviderType {
	case Anthropic:
		req.Header.Set("x-api-key", string(secret))
		req.Header.Set("anthropic-version", "2023-06-01")
	case Gemini:
		req.Header.Set("x-goog-api-key", string(secret))
	default:
		req.Header.Set("Authorization", "Bearer "+string(secret))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrSSRFBlocked) {
			return nil, ErrSSRFBlocked
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrAIUpstream
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w (HTTP %d)", ErrAIUpstream, resp.StatusCode)
	}
	return resp, nil
}
