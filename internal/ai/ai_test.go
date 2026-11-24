package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
)

const testSecret = "sk-example-private-key-a1b2"

func TestSafeHTTPClient(t *testing.T) {
	t.Parallel()
	client := NewSafeHTTPClient(time.Second, false)
	for _, target := range []string{
		"http://127.0.0.1", "https://127.1.2.3", "https://169.254.169.254", "https://10.0.0.1",
		"https://172.16.0.1", "https://192.168.0.1", "https://100.64.0.1", "https://[::1]",
		"https://[::ffff:10.0.0.1]", "https://[fc00::1]", "https://[fe80::1]", "https://[ff02::1]",
		"https://0.0.0.1", "https://[::]", "https://224.0.0.2", "http://example.com",
	} {
		_, err := client.Get(target)
		var blocked *SSRFBlockedError
		if !errors.Is(err, ErrSSRFBlocked) || !errors.As(err, &blocked) {
			t.Errorf("%s: expected typed SSRF error, got %v", target, err)
		}
	}
	var dnsCalls atomic.Int32
	mixed := newSafeHTTPClient(time.Second, false, func(_ context.Context, network, host string) ([]netip.Addr, error) {
		dnsCalls.Add(1)
		if host != "rebound.invalid" || network != "ip" {
			t.Errorf("unexpected lookup of %s/%s", network, host)
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("::ffff:169.254.169.254")}, nil
	})
	if _, err := mixed.Get("https://rebound.invalid"); !errors.Is(err, ErrSSRFBlocked) || dnsCalls.Load() != 1 {
		t.Fatalf("mixed DNS answer was not rejected before dialing: %v", err)
	}
	var destinationCalls atomic.Int32
	otherOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer otherOrigin.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same-origin":
			w.Header().Set("Location", "/destination")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "/cross-origin":
			w.Header().Set("Location", otherOrigin.URL+"/destination")
			w.WriteHeader(http.StatusMovedPermanently)
		case "/no-location":
			w.WriteHeader(http.StatusNotModified)
		default:
			destinationCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer upstream.Close()
	testClient := NewSafeHTTPClient(time.Second, true)
	for _, path := range []string{"/same-origin", "/cross-origin", "/no-location"} {
		if _, err := testClient.Get(upstream.URL + path); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("%s: expected SSRF error, got %v", path, err)
		}
	}
	if destinationCalls.Load() != 0 {
		t.Fatal("redirect was followed")
	}
	resp, err := testClient.Get(upstream.URL + "/destination")
	if err != nil {
		t.Fatalf("test loopback exception: %v", err)
	}
	resp.Body.Close()
	for _, target := range []string{"http://example.com", "https://169.254.169.254"} {
		if _, err := testClient.Get(target); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("%s escaped policy in test mode: %v", target, err)
		}
	}
}

func TestProviderKeyBindingAndMasking(t *testing.T) {
	t.Parallel()
	kek, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	nonce, encrypted, err := sealAPIKey(kek, "provider-a", 1, []byte(testSecret))
	if err != nil || len(nonce) != 12 || bytes.Contains(encrypted, []byte(testSecret)) {
		t.Fatalf("incorrect AES-GCM envelope: %v", err)
	}
	derived, err := mrypto.DeriveSubkey(kek[:], nil, "mokkinote:ai-provider-key:v1")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := mrypto.OpenAESGCM(derived, []byte("mokkinote:ai-provider:v1|provider-a|1"), nonce, encrypted)
	if err != nil || string(plain) != testSecret {
		t.Fatalf("contract AAD did not decrypt: %v", err)
	}
	for _, target := range []struct {
		id      string
		version int
	}{{"provider-b", 1}, {"provider-a", 2}} {
		if plain, err := openAPIKey(kek, target.id, target.version, nonce, encrypted); err == nil || plain != nil {
			t.Fatal("mismatched row or version authenticated")
		}
	}
	encrypted[len(encrypted)-1] ^= 1
	if plain, err := openAPIKey(kek, "provider-a", 1, nonce, encrypted); err == nil || plain != nil {
		t.Fatal("tampered ciphertext authenticated")
	}
	for raw, want := range map[string]string{testSecret: "sk-...a1b2", "short": "***", "十二三四五六七八九十一二三": "...十一二三"} {
		if got := MaskAPIKey(raw); got != want || strings.Contains(got, raw) {
			t.Errorf("unexpected mask %q", got)
		}
	}
}

func TestProviderStore(t *testing.T) {
	t.Parallel()
	svc, store := newAIService(t)
	ctx := t.Context()
	if _, err := svc.GetDefaultEnabledProvider(ctx); !errors.Is(err, ErrAINotConfigured) {
		t.Fatalf("empty default: %v", err)
	}
	req := CreateProviderRequest{Name: "first", ProviderType: OpenAICompatible, BaseURL: "https://example.com/v1/",
		APIKey: testSecret, ChatModel: "chat", IsDefault: true}
	first, err := svc.CreateProvider(ctx, "admin", req)
	if err != nil {
		t.Fatal(err)
	}
	before, err := readProvider(ctx, store.Reader(), `id = ?`, true, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateProvider(ctx, "missing-user", req); err == nil {
		t.Fatal("expected foreign key error")
	}
	if current, err := svc.GetDefaultEnabledProvider(ctx); err != nil || current.ID != first.ID || !current.IsDefault {
		t.Fatalf("failed write cleared committed default: %+v, %v", current, err)
	}
	req.Name = "second"
	second, err := svc.CreateProvider(ctx, "admin", req)
	if err != nil {
		t.Fatal(err)
	}
	rotated := "sk-rotated-private-key-c3d4"
	updated, err := svc.UpdateProvider(ctx, first.ID, UpdateProviderRequest{APIKey: &rotated})
	if err != nil {
		t.Fatal(err)
	}
	after, err := readProvider(ctx, store.Reader(), `id = ?`, true, first.ID)
	if err != nil || after.version != before.version+1 || bytes.Equal(after.nonce, before.nonce) || updated.IsDefault {
		t.Fatalf("rotation failed: %v", err)
	}
	plain, err := svc.decrypt(after)
	if err != nil || string(plain) != rotated {
		t.Fatalf("rotated credential failed to decrypt: %v", err)
	}
	clear(plain)
	items, err := svc.ListProviders(ctx)
	if err != nil || len(items) != 2 || items[0].ID != second.ID {
		t.Fatalf("provider list: %+v, %v", items, err)
	}
	encoded, err := json.Marshal(items)
	if err != nil || bytes.Contains(encoded, []byte(testSecret)) || bytes.Contains(encoded, []byte(rotated)) ||
		bytes.Contains(encoded, []byte("ciphertext")) || !bytes.Contains(encoded, []byte("sk-...c3d4")) {
		t.Fatalf("provider list did not redact credentials: %v", err)
	}
	var wg sync.WaitGroup
	isDefault := true
	for _, id := range []string{first.ID, second.ID} {
		wg.Go(func() {
			if _, err := svc.UpdateProvider(ctx, id, UpdateProviderRequest{IsDefault: &isDefault}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var defaultCount int
	if err := store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_providers WHERE is_default = 1`).Scan(&defaultCount); err != nil || defaultCount != 1 {
		t.Fatalf("expected 1 default, got %d: %v", defaultCount, err)
	}
	if err := svc.DeleteProvider(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetProvider(ctx, second.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("deleted provider lookup: %v", err)
	}
	blocked := "https://169.254.169.254"
	if _, err := svc.UpdateProvider(ctx, first.ID, UpdateProviderRequest{BaseURL: &blocked}); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("blocked provider URL update: %v", err)
	}
}

func TestMultimodalStreams(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider, path, query, header, headerValue, imageField, imageValue string
		frames                                                             []string
	}{
		{OpenAICompatible, "/v1/chat/completions", "", "Authorization", "Bearer " + testSecret, `"type":"image_url"`,
			"data:image/png;base64,AQID", []string{`{"choices":[{"delta":{"content":"Hello"}}]}`,
				`{"choices":[{"delta":{"content":" there"},"finish_reason":"stop"}]}`, `[DONE]`}},
		{Anthropic, "/v1/messages", "", "X-Api-Key", testSecret, `"media_type":"image/png"`, `"data":"AQID"`,
			[]string{`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}`,
				`{"type":"content_block_delta","delta":{"type":"text_delta","text":" there"}}`, `{"type":"message_stop"}`}},
		{Gemini, "/v1/models/vision:streamGenerateContent", "alt=sse", "X-Goog-Api-Key", testSecret, `"inline_data"`, `"data":"AQID"`,
			[]string{`{"candidates":[{"content":{"parts":[{"thought":true,"text":"hidden"},{"text":"Hello"}]}}]}`,
				`{"candidates":[{"content":{"parts":[{"text":" there"}]},"finishReason":"STOP"}]}`}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Parallel()
			svc, _ := newAIService(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tc.path || r.URL.RawQuery != tc.query || r.Header.Get(tc.header) != tc.headerValue {
					t.Error("unexpected upstream route or authentication")
				}
				if tc.provider == Anthropic && r.Header.Get("anthropic-version") != "2023-06-01" {
					t.Error("missing Anthropic API version")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Contains(body, []byte(tc.imageField)) || !bytes.Contains(body, []byte(tc.imageValue)) ||
					!bytes.Contains(body, []byte("look here")) || !bytes.Contains(body, []byte("companion prompt")) {
					t.Errorf("invalid multimodal payload: %s (%v)", body, err)
				}
				if tc.provider != Gemini && (!bytes.Contains(body, []byte(`"stream":true`)) || !bytes.Contains(body, []byte(`"model":"vision"`))) {
					t.Error("wrong vision model or missing stream flag")
				}
				writeFrames(w, tc.frames...)
			}))
			defer server.Close()
			createAIProvider(t, svc, CreateProviderRequest{Name: tc.provider, ProviderType: tc.provider, BaseURL: server.URL + "/v1",
				APIKey: testSecret, ChatModel: "chat", VisionModel: "vision"})
			var deltas []string
			err := svc.StreamChat(t.Context(), ChatRequest{System: "companion prompt", Messages: []Message{{Role: "user", Text: "look here",
				Image: &Image{MIMEType: "image/png", Data: []byte{1, 2, 3}}}}}, func(delta string) error {
				deltas = append(deltas, delta)
				return nil
			})
			if err != nil || len(deltas) != 2 || strings.Join(deltas, "") != "Hello there" {
				t.Fatalf("unexpected deltas %q: %v", deltas, err)
			}
		})
	}
}

func TestWhisperAndProviderProbe(t *testing.T) {
	t.Parallel()
	svc, _ := newAIService(t)
	if _, err := svc.Transcribe(t.Context(), "voice.webm", "audio/webm", []byte("voice")); !errors.Is(err, ErrSTTNotConfigured) {
		t.Fatalf("unconfigured transcription: %v", err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+testSecret {
			t.Error("missing bearer authentication")
		}
		switch r.URL.Path {
		case "/v1/models":
			if r.Method != http.MethodGet {
				t.Error("wrong probe method")
			}
			io.WriteString(w, `{"data":[]}`)
		case "/v1/audio/transcriptions":
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Errorf("missing multipart file: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer file.Close()
			data, err := io.ReadAll(file)
			if err != nil || string(data) != "voice" || header.Filename != "voice.webm" ||
				header.Header.Get("Content-Type") != "audio/webm" || r.FormValue("model") != "whisper-1" || r.Method != http.MethodPost {
				t.Error("invalid Whisper multipart request")
			}
			io.WriteString(w, `{"text":"hello from Whisper","language":"en"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	enabled := false
	provider := createAIProvider(t, svc, CreateProviderRequest{Name: "Whisper", ProviderType: OpenAICompatible,
		BaseURL: server.URL + "/v1", APIKey: testSecret, STTModel: "whisper-1", Enabled: &enabled})
	if _, err := svc.Transcribe(t.Context(), "voice.webm", "audio/webm", []byte("voice")); !errors.Is(err, ErrSTTNotConfigured) {
		t.Fatalf("disabled transcription: %v", err)
	}
	if _, err := svc.TestProvider(t.Context(), provider.ID); !errors.Is(err, ErrAINotConfigured) || requests.Load() != 0 {
		t.Fatalf("provider test attempted a request without enabled configuration: %v", err)
	}
	enabled = true
	if _, err := svc.UpdateProvider(t.Context(), provider.ID, UpdateProviderRequest{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Transcribe(t.Context(), "voice.webm", "audio/webm", []byte("voice"))
	if err != nil || result.Text != "hello from Whisper" || result.Language == nil || *result.Language != "en" {
		t.Fatalf("transcription: %+v, %v", result, err)
	}
	probe, err := svc.TestProvider(t.Context(), provider.ID)
	if err != nil || !probe.OK || probe.CheckedEndpoint != server.URL+"/v1/models" || requests.Load() != 2 {
		t.Fatalf("provider probe: %+v, %v", probe, err)
	}
}

func TestStreamErrorsAndCredentialRedaction(t *testing.T) {
	t.Parallel()
	svc, _ := newAIService(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/failure/chat/completions":
			http.Error(w, testSecret, http.StatusUnauthorized)
		case "/truncated/chat/completions":
			writeFrames(w, `{"choices":[{"delta":{"content":"partial"}}]}`)
		default:
			first, _ := json.Marshal(testSecret[:10])
			second, _ := json.Marshal(testSecret[10:])
			writeFrames(w, fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, first),
				fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, second), `[DONE]`)
		}
	}))
	defer server.Close()
	provider := createAIProvider(t, svc, CreateProviderRequest{Name: "OpenAI", ProviderType: OpenAICompatible,
		BaseURL: server.URL + "/failure", APIKey: testSecret, ChatModel: "chat"})
	chat := ChatRequest{Messages: []Message{{Role: "user", Text: "hello"}}}
	if err := svc.StreamChat(t.Context(), chat, nil); !errors.Is(err, ErrAIUpstream) || strings.Contains(err.Error(), testSecret) {
		t.Fatalf("upstream error was not sanitized: %v", err)
	}
	for _, path := range []string{"/truncated", "/redaction"} {
		endpoint := server.URL + path
		if _, err := svc.UpdateProvider(t.Context(), provider.ID, UpdateProviderRequest{BaseURL: &endpoint}); err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		err := svc.StreamChat(t.Context(), chat, func(delta string) error { output.WriteString(delta); return nil })
		if path == "/truncated" && (!errors.Is(err, ErrAIUpstream) || output.String() != "partial") {
			t.Fatalf("truncated stream was not detected: %v", err)
		}
		if path == "/redaction" && (err != nil || output.String() != "[redacted]") {
			t.Fatalf("streamed key was not redacted: %v", err)
		}
	}
	stop := errors.New("stop sending")
	if err := svc.StreamChat(t.Context(), chat, func(string) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("callback error did not propagate: %v", err)
	}
}

func writeFrames(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
		w.(http.Flusher).Flush()
	}
}

func createAIProvider(t *testing.T, svc *Service, req CreateProviderRequest) *Provider {
	t.Helper()
	provider, err := svc.CreateProvider(t.Context(), "admin", req)
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func newAIService(t *testing.T) (*Service, *db.Store) {
	t.Helper()
	keys := &mrypto.UnlockedKeys{DEKDB: [32]byte{1}, KEKAttach: [32]byte{2}}
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "ai.db"), keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close(); keys.Zero() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := store.WithWriteTx(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO users (id, username, role, password_hash, created_at_ms, updated_at_ms)
			VALUES ('admin', 'admin', 'ADMIN', '', 0, 0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return NewService(store, keys, true), store
}
