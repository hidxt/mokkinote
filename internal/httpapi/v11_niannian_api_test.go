package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/niannian"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const testV11SecretKey = "sk-niannian-live-secret-9999"

// 1x1 valid PNG pixel for real attachment upload testing.
var testTinyPNG = func() []byte {
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	return b
}()

type v11TestEnv struct {
	srv         *Server
	adminToken  string
	adminPAT    string
	bobToken    string
	store       *db.Store
	keys        mrypto.UnlockedKeys
	attSvc      *attachments.Service
}

func setupV11TestEnv(t *testing.T, allowLoopbackAI bool) *v11TestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "data", "mokkinote.db")
	manifestPath := filepath.Join(tmp, "keys", "key-manifest.json")

	kek, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	m, keys, recKey, err := mrypto.BootstrapManifest(manifestPath, kek)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dbPath, keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DataDir:      filepath.Join(tmp, "data"),
		DBPath:       dbPath,
		ManifestPath: manifestPath,
		DefaultTZ:    "Asia/Shanghai",
	}
	fc := auth.NewFakeClock(time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC))
	authSvc := auth.NewService(store, cfg, &keys, m.RecoveryKeyFingerprint, recKey, fc)
	setupToken, err := authSvc.EnsureBootstrapRow(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	syncSvc := msync.NewService(store, msync.NewHub(), fc)
	notesSvc := notes.NewService(store, authSvc, syncSvc, fc)
	attSvc, err := attachments.NewService(store, cfg, &keys, authSvc, syncSvc, fc)
	if err != nil {
		t.Fatal(err)
	}
	aiSvc := ai.NewService(store, &keys, allowLoopbackAI)
	nnSvc := niannian.NewService(store, aiSvc, attSvc, notesSvc, syncSvc.Hub(), fc.Now)

	t.Cleanup(func() {
		attSvc.WaitJobs()
		_ = store.Close()
		keys.Zero()
	})

	srv := NewServerWithServices(cfg, authSvc, Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		AI:          aiSvc,
		Niannian:    nnSvc,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	// Bootstrap admin
	initRec := doJSONReq(srv, http.MethodPost, "/api/v1/bootstrap/init", map[string]any{
		"setupToken": setupToken, "username": "owner", "password": "OwnerStrong#2026!", "instanceTimezone": "Asia/Shanghai",
	}, nil, nil)
	if initRec.Code != http.StatusCreated {
		t.Fatalf("bootstrap init %d: %s", initRec.Code, initRec.Body.String())
	}
	var initEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initEnv)
	adminToken := initEnv.Data.AccessToken
	adminHdr := map[string]string{"Authorization": "Bearer " + adminToken}

	// Create admin PAT to verify JWT-only enforcement on /admin/ai/providers
	patRec := doJSONReq(srv, http.MethodPost, "/api/v1/auth/tokens", map[string]any{
		"name": "cli-pat", "scopes": []string{"*"},
	}, adminHdr, nil)
	if patRec.Code != http.StatusCreated {
		t.Fatalf("create pat %d: %s", patRec.Code, patRec.Body.String())
	}
	var patEnv struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(patRec.Body.Bytes(), &patEnv)

	// Create second regular user bob for cross-user isolation checks
	bobCreateRec := doJSONReq(srv, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "bob", "password": "BobStrongPass#2026!", "role": "USER",
	}, adminHdr, nil)
	if bobCreateRec.Code != http.StatusCreated {
		t.Fatalf("create bob %d: %s", bobCreateRec.Code, bobCreateRec.Body.String())
	}
	bobLoginRec := doJSONReq(srv, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "bob", "password": "BobStrongPass#2026!", "clientType": "cli",
	}, nil, nil)
	if bobLoginRec.Code != http.StatusOK {
		t.Fatalf("bob login %d: %s", bobLoginRec.Code, bobLoginRec.Body.String())
	}
	var bobEnv struct {
		Data struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(bobLoginRec.Body.Bytes(), &bobEnv)

	return &v11TestEnv{
		srv:        srv,
		adminToken: adminToken,
		adminPAT:   patEnv.Data.Token,
		bobToken:   bobEnv.Data.AccessToken,
		store:      store,
		keys:       keys,
		attSvc:     attSvc,
	}
}

func doMultipartReq(srv *Server, path string, token string, fieldName, filename, contentType string, content []byte, extraFields map[string]string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range extraFields {
		_ = mw.WriteField(k, v)
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, filename))
	h.Set("Content-Type", contentType)
	part, _ := mw.CreatePart(h)
	_, _ = part.Write(content)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestV11AdminAIProviderSecurityAndSSRF(t *testing.T) {
	env := setupV11TestEnv(t, false) // Production SSRF netguard: loopback strictly blocked!

	// 1. Unauthenticated -> 401
	rec := doJSONReq(env.srv, http.MethodGet, "/api/v1/admin/ai/providers", nil, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}

	// 2. Non-admin USER -> 403
	bobHdr := map[string]string{"Authorization": "Bearer " + env.bobToken}
	rec = doJSONReq(env.srv, http.MethodGet, "/api/v1/admin/ai/providers", nil, bobHdr, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d", rec.Code)
	}

	// 3. Admin PAT -> 403 (RequireJWTOnly strictly enforced)
	patHdr := map[string]string{"Authorization": "Bearer " + env.adminPAT}
	rec = doJSONReq(env.srv, http.MethodGet, "/api/v1/admin/ai/providers", nil, patHdr, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for admin PAT on /admin/ai/providers, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Admin JWT creating SSRF target -> 400 SSRF_BLOCKED
	adminHdr := map[string]string{"Authorization": "Bearer " + env.adminToken}
	for _, badURL := range []string{"http://127.0.0.1:8080/v1", "https://169.254.169.254/latest", "https://10.0.0.1/v1"} {
		rec = doJSONReq(env.srv, http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
			"name":         "BadTarget",
			"providerType": "openai_compatible",
			"baseUrl":      badURL,
			"apiKey":       testV11SecretKey,
			"chatModel":    "gpt-4o-mini",
		}, adminHdr, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"SSRF_BLOCKED"`) {
			t.Fatalf("expected 400 SSRF_BLOCKED for %s, got %d: %s", badURL, rec.Code, rec.Body.String())
		}
	}

	// 5. Unconfigured STT returns 503 STT_NOT_CONFIGURED (so frontend cleanly falls back to Web Speech API)
	rec = doMultipartReq(env.srv, "/api/v1/niannian/transcribe", env.adminToken, "audio", "clip.webm", "audio/webm", []byte("fake-audio"), nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"STT_NOT_CONFIGURED"`) {
		t.Fatalf("expected 503 STT_NOT_CONFIGURED, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Unconfigured AI chat returns 503 AI_NOT_CONFIGURED
	mRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments", map[string]any{"title": "Quiet evening"}, adminHdr, nil)
	if mRec.Code != http.StatusCreated {
		t.Fatalf("create moment %d: %s", mRec.Code, mRec.Body.String())
	}
	var mEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(mRec.Body.Bytes(), &mEnv)

	chatRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+mEnv.Data.ID+"/chat", map[string]any{
		"content": "hello",
	}, map[string]string{"Authorization": "Bearer " + env.adminToken, "Accept": "text/event-stream"}, nil)
	if chatRec.Code != http.StatusServiceUnavailable || !strings.Contains(chatRec.Body.String(), `"AI_NOT_CONFIGURED"`) {
		t.Fatalf("expected 503 AI_NOT_CONFIGURED, got %d: %s", chatRec.Code, chatRec.Body.String())
	}
}

func TestV11NiannianFullLifecycleHTTPAndSSE(t *testing.T) {
	env := setupV11TestEnv(t, true) // Allow loopback httptest upstream for E2E mock AI & Whisper

	var chatCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testV11SecretKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-4o"}]}`)
		case "/v1/audio/transcriptions":
			if r.FormValue("language") != "zh" {
				t.Errorf("expected language=zh forwarded to whisper, got %q", r.FormValue("language"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"今天在海边吹风很舒服","language":"zh"}`)
		case "/v1/chat/completions":
			bodyBytes, _ := io.ReadAll(r.Body)
			bodyStr := string(bodyBytes)
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)

			sendFrames := func(chunks ...string) {
				for _, c := range chunks {
					b, _ := json.Marshal(c)
					_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", string(b))
					fl.Flush()
				}
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				fl.Flush()
			}

			switch {
			case strings.Contains(bodyStr, "Extract at most five durable personal facts"):
				sendFrames(`[{"content":"喜欢在秋天的海边散步","quote":"我特别喜欢在秋天的海边散步"}]`)
			case strings.Contains(bodyStr, "Write a natural first-person diary"):
				sendFrames("# 秋日海风\n\n", "今天傍晚在海边走了很久，", "微凉的风让人格外安心。")
			case strings.Contains(bodyStr, "请写一句温暖的开场白"):
				sendFrames("这张照片里的光影好温柔，", "当时你在想些什么呢？")
			default:
				chatCalls.Add(1)
				sendFrames("听起来好惬意呀，", "秋天的海风确实很治愈。")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	adminHdr := map[string]string{"Authorization": "Bearer " + env.adminToken}
	bobHdr := map[string]string{"Authorization": "Bearer " + env.bobToken}

	// 1. Admin creates OpenAI-compatible multimodal + Whisper provider
	provRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/admin/ai/providers", map[string]any{
		"name":         "MockOpenAI",
		"providerType": "openai_compatible",
		"baseUrl":      upstream.URL + "/v1",
		"apiKey":       testV11SecretKey,
		"chatModel":    "gpt-4o-mini",
		"visionModel":  "gpt-4o",
		"sttModel":     "whisper-1",
		"enabled":      true,
		"isDefault":    true,
	}, adminHdr, nil)
	if provRec.Code != http.StatusCreated {
		t.Fatalf("create provider %d: %s", provRec.Code, provRec.Body.String())
	}
	if strings.Contains(provRec.Body.String(), testV11SecretKey) {
		t.Fatalf("API key leaked in create provider response!")
	}
	if provRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("expected private, no-store header, got %q", provRec.Header().Get("Cache-Control"))
	}
	var provEnv struct {
		Data struct {
			ID         string `json:"id"`
			APIKeyHint string `json:"apiKeyHint"`
		} `json:"data"`
	}
	_ = json.Unmarshal(provRec.Body.Bytes(), &provEnv)
	if provEnv.Data.APIKeyHint != "sk-...9999" {
		t.Fatalf("unexpected apiKeyHint %q", provEnv.Data.APIKeyHint)
	}

	// 2. Test provider connectivity probe
	testRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/admin/ai/providers/"+provEnv.Data.ID+"/test", map[string]any{}, adminHdr, nil)
	if testRec.Code != http.StatusOK || !strings.Contains(testRec.Body.String(), `"ok":true`) {
		t.Fatalf("test provider %d: %s", testRec.Code, testRec.Body.String())
	}

	// 3. Settings reflect aiConfigured=true & sttConfigured=true; PATCH updates companionName & density
	setRec := doJSONReq(env.srv, http.MethodGet, "/api/v1/niannian/settings", nil, adminHdr, nil)
	if setRec.Code != http.StatusOK || !strings.Contains(setRec.Body.String(), `"aiConfigured":true`) || !strings.Contains(setRec.Body.String(), `"sttConfigured":true`) {
		t.Fatalf("get settings %d: %s", setRec.Code, setRec.Body.String())
	}
	patchSetRec := doJSONReq(env.srv, http.MethodPatch, "/api/v1/niannian/settings", map[string]any{
		"companionName":   "小念",
		"personaPrompt":   "温柔克制",
		"particleDensity": "high",
	}, adminHdr, nil)
	if patchSetRec.Code != http.StatusOK || !strings.Contains(patchSetRec.Body.String(), `"particleDensity":"high"`) {
		t.Fatalf("patch settings %d: %s", patchSetRec.Code, patchSetRec.Body.String())
	}

	// 4. Upload real PNG photo attachment & create moment with photo greeting
	attRec := doMultipartReq(env.srv, "/api/v1/attachments", env.adminToken, "file", "sunset.png", "image/png", testTinyPNG, nil)
	if attRec.Code != http.StatusCreated {
		t.Fatalf("upload photo %d: %s", attRec.Code, attRec.Body.String())
	}
	var attEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(attRec.Body.Bytes(), &attEnv)

	createMRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments", map[string]any{
		"attachmentId":         attEnv.Data.ID,
		"title":                "海边落日",
		"momentDate":           "2026-11-24",
		"triggerPhotoGreeting": true,
	}, adminHdr, nil)
	if createMRec.Code != http.StatusCreated {
		t.Fatalf("create photo moment %d: %s", createMRec.Code, createMRec.Body.String())
	}
	var momentEnv struct {
		Data struct {
			ID            string `json:"id"`
			AttachmentURL string `json:"attachmentUrl"`
			Revision      int64  `json:"revision"`
			Messages      []struct {
				Role      string `json:"role"`
				InputMode string `json:"inputMode"`
				Content   string `json:"content"`
			} `json:"messages"`
		} `json:"data"`
	}
	_ = json.Unmarshal(createMRec.Body.Bytes(), &momentEnv)
	momentID := momentEnv.Data.ID
	if len(momentEnv.Data.Messages) != 1 || momentEnv.Data.Messages[0].InputMode != "photo_greeting" {
		t.Fatalf("expected 1 photo_greeting message, got %+v", momentEnv.Data.Messages)
	}

	// 5. Cross-user isolation: bob cannot read/update/chat/delete owner's moment (404)
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/niannian/moments/" + momentID, nil},
		{http.MethodPatch, "/api/v1/niannian/moments/" + momentID, map[string]any{"expectedRevision": 1, "title": "stolen"}},
		{http.MethodPost, "/api/v1/niannian/moments/" + momentID + "/chat", map[string]any{"content": "hijack"}},
		{http.MethodPost, "/api/v1/niannian/moments/" + momentID + "/diary:generate", map[string]any{"stream": false}},
		{http.MethodPost, "/api/v1/niannian/moments/" + momentID + "/diary:save-note", map[string]any{}},
		{http.MethodDelete, "/api/v1/niannian/moments/" + momentID, nil},
	} {
		rec := doJSONReq(env.srv, tc.method, tc.path, tc.body, bobHdr, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 isolation for bob on %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 6. Optimistic lock check on PATCH moment (stale -> 409, valid If-Match -> 200)
	staleRec := doJSONReq(env.srv, http.MethodPatch, "/api/v1/niannian/moments/"+momentID, map[string]any{
		"expectedRevision": 99,
		"title":            "stale",
	}, adminHdr, nil)
	if staleRec.Code != http.StatusConflict || !strings.Contains(staleRec.Body.String(), `"REVISION_CONFLICT"`) {
		t.Fatalf("expected 409 REVISION_CONFLICT, got %d: %s", staleRec.Code, staleRec.Body.String())
	}
	patchMRec := doJSONReq(env.srv, http.MethodPatch, "/api/v1/niannian/moments/"+momentID, map[string]any{
		"title": "秋日海边落日",
	}, map[string]string{"Authorization": "Bearer " + env.adminToken, "If-Match": fmt.Sprintf(`"%d"`, momentEnv.Data.Revision)}, nil)
	if patchMRec.Code != http.StatusOK || patchMRec.Header().Get("ETag") != `"2"` {
		t.Fatalf("patch moment with If-Match %d (ETag=%s): %s", patchMRec.Code, patchMRec.Header().Get("ETag"), patchMRec.Body.String())
	}

	// 7. SSE Chat + automatic traceable memory extraction
	chatRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/chat", map[string]any{
		"content":         "今天吹海风很舒服，我特别喜欢在秋天的海边散步。",
		"inputMode":       "voice",
		"clientMessageId": "msg-client-001",
	}, map[string]string{"Authorization": "Bearer " + env.adminToken, "Accept": "text/event-stream, application/json"}, nil)
	if chatRec.Code != http.StatusOK || !strings.Contains(chatRec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("chat SSE %d (ct=%s): %s", chatRec.Code, chatRec.Header().Get("Content-Type"), chatRec.Body.String())
	}
	sseBody := chatRec.Body.String()
	for _, expected := range []string{"event: delta\n", "event: memory_extracted\n", "喜欢在秋天的海边散步", "event: done\n", `"assistantMessage"`} {
		if !strings.Contains(sseBody, expected) {
			t.Fatalf("chat SSE missing %q in:\n%s", expected, sseBody)
		}
	}

	// 8. Traceable Memories CRUD + cross-user isolation
	memListRec := doJSONReq(env.srv, http.MethodGet, "/api/v1/niannian/memories", nil, adminHdr, nil)
	if memListRec.Code != http.StatusOK || !strings.Contains(memListRec.Body.String(), "秋日海边落日") {
		t.Fatalf("list memories %d: %s", memListRec.Code, memListRec.Body.String())
	}
	manualMemRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/memories", map[string]any{
		"content":        "周末喜欢去老城喝手冲咖啡",
		"sourceMomentId": momentID,
		"sourceQuote":    "手冲咖啡",
	}, adminHdr, nil)
	if manualMemRec.Code != http.StatusCreated {
		t.Fatalf("create manual memory %d: %s", manualMemRec.Code, manualMemRec.Body.String())
	}
	var manualMemEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(manualMemRec.Body.Bytes(), &manualMemEnv)
	// Bob cannot delete owner's memory
	if delBob := doJSONReq(env.srv, http.MethodDelete, "/api/v1/niannian/memories/"+manualMemEnv.Data.ID, nil, bobHdr, nil); delBob.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for bob deleting owner memory, got %d", delBob.Code)
	}
	if delOwner := doJSONReq(env.srv, http.MethodDelete, "/api/v1/niannian/memories/"+manualMemEnv.Data.ID, nil, adminHdr, nil); delOwner.Code != http.StatusOK {
		t.Fatalf("owner delete memory %d: %s", delOwner.Code, delOwner.Body.String())
	}

	// 9. Diary generation (SSE stream=true AND JSON stream=false)
	diarySSERec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:generate", map[string]any{
		"stream":    true,
		"styleHint": "简短克制",
	}, map[string]string{"Authorization": "Bearer " + env.adminToken, "Accept": "text/event-stream, application/json"}, nil)
	if diarySSERec.Code != http.StatusOK || !strings.Contains(diarySSERec.Body.String(), "event: delta\n") || !strings.Contains(diarySSERec.Body.String(), "event: done\n") || !strings.Contains(diarySSERec.Body.String(), "秋日海风") {
		t.Fatalf("diary SSE %d: %s", diarySSERec.Code, diarySSERec.Body.String())
	}

	diaryJSONRec := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:generate", map[string]any{
		"stream": false,
	}, adminHdr, nil)
	if diaryJSONRec.Code != http.StatusOK || !strings.Contains(diaryJSONRec.Body.String(), `"diaryRevision":2`) {
		t.Fatalf("diary JSON %d: %s", diaryJSONRec.Code, diaryJSONRec.Body.String())
	}

	// 10. Idempotent diary:save-note -> PRIVATE MokkiNote note + attachment + sync_change_log
	saveKey := "idemp-save-niannian-001"
	saveRec1 := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:save-note", map[string]any{},
		map[string]string{"Authorization": "Bearer " + env.adminToken, "Idempotency-Key": saveKey}, nil)
	if saveRec1.Code != http.StatusOK {
		t.Fatalf("save-note 1st %d: %s", saveRec1.Code, saveRec1.Body.String())
	}
	var saveEnv1 struct {
		Data struct {
			AlreadySaved bool `json:"alreadySaved"`
			Note         struct {
				ID            string   `json:"id"`
				Visibility    string   `json:"visibility"`
				Tags          []string `json:"tags"`
				AttachmentIDs []string `json:"attachmentIds"`
			} `json:"note"`
		} `json:"data"`
	}
	_ = json.Unmarshal(saveRec1.Body.Bytes(), &saveEnv1)
	if saveEnv1.Data.AlreadySaved || saveEnv1.Data.Note.ID == "" || saveEnv1.Data.Note.Visibility != "private" ||
		len(saveEnv1.Data.Note.AttachmentIDs) != 1 || saveEnv1.Data.Note.AttachmentIDs[0] != attEnv.Data.ID ||
		len(saveEnv1.Data.Note.Tags) == 0 || saveEnv1.Data.Note.Tags[0] != "念念" {
		t.Fatalf("unexpected 1st save-note result: %s", saveRec1.Body.String())
	}

	saveRec2 := doJSONReq(env.srv, http.MethodPost, "/api/v1/niannian/moments/"+momentID+"/diary:save-note", map[string]any{
		"idempotencyKey": saveKey,
	}, adminHdr, nil)
	if saveRec2.Code != http.StatusOK || !strings.Contains(saveRec2.Body.String(), `"alreadySaved":true`) || !strings.Contains(saveRec2.Body.String(), saveEnv1.Data.Note.ID) {
		t.Fatalf("2nd idempotent save-note %d: %s", saveRec2.Code, saveRec2.Body.String())
	}

	// Verify sync_change_log emitted note upsert
	syncRec := doJSONReq(env.srv, http.MethodGet, "/api/v1/sync/changes?since_seq=0", nil, adminHdr, nil)
	if syncRec.Code != http.StatusOK || !strings.Contains(syncRec.Body.String(), saveEnv1.Data.Note.ID) {
		t.Fatalf("expected saved note in /sync/changes, got %d: %s", syncRec.Code, syncRec.Body.String())
	}

	// 11. Whisper audio transcription with language forwarded
	sttRec := doMultipartReq(env.srv, "/api/v1/niannian/transcribe", env.adminToken, "audio", "voice.webm", "audio/webm", []byte("opus-data"), map[string]string{"language": "zh"})
	if sttRec.Code != http.StatusOK || !strings.Contains(sttRec.Body.String(), "今天在海边吹风很舒服") {
		t.Fatalf("transcribe %d: %s", sttRec.Code, sttRec.Body.String())
	}

	// 12. List moments (recent & calendar) and permanent delete
	listCalRec := doJSONReq(env.srv, http.MethodGet, "/api/v1/niannian/moments?view=calendar&date=2026-11-24", nil, adminHdr, nil)
	if listCalRec.Code != http.StatusOK || !strings.Contains(listCalRec.Body.String(), momentID) {
		t.Fatalf("list calendar moments %d: %s", listCalRec.Code, listCalRec.Body.String())
	}
	delRec := doJSONReq(env.srv, http.MethodDelete, "/api/v1/niannian/moments/"+momentID+"?permanent=true", nil, adminHdr, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("permanent delete moment %d: %s", delRec.Code, delRec.Body.String())
	}
	if getAfterDel := doJSONReq(env.srv, http.MethodGet, "/api/v1/niannian/moments/"+momentID, nil, adminHdr, nil); getAfterDel.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after permanent delete, got %d", getAfterDel.Code)
	}
}
