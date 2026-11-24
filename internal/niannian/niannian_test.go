package niannian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const (
	alice      = "test-user-a"
	bob        = "test-admin-b"
	fixtureKey = "sk-fixture-key-1234"
)

type testServices struct {
	*Service
	db          *db.Store
	provider    *ai.Service
	attachments *attachments.Service
	hub         *msync.Hub
}

func setupNiannian(t *testing.T) testServices {
	t.Helper()
	dir := t.TempDir()
	key, err := mrypto.GenerateRandomKey32()
	if err != nil {
		t.Fatal(err)
	}
	keys := &mrypto.UnlockedKeys{DEKDB: key, KEKAttach: [32]byte{19, 23}, ActiveAttachKeyVer: 1}
	path := filepath.Join(dir, "niannian.db")
	store, err := db.Open(t.Context(), path, keys.DEKDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close(); keys.Zero() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.AssertEncryptedHeader(path); err != nil {
		t.Fatal(err)
	}
	var migrations int
	if err := store.Reader().QueryRowContext(t.Context(), `SELECT count(*) FROM schema_migrations WHERE version IN (1, 2)`).Scan(&migrations); err != nil || migrations != 2 {
		t.Fatalf("both migrations must be applied: count=%d, %v", migrations, err)
	}
	if err := store.WithWriteTx(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO users (id, username, role, password_hash, created_at_ms, updated_at_ms)
			VALUES (?, 'alice', 'USER', '', 0, 0), (?, 'bob', 'ADMIN', '', 0, 0)`, alice, bob)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	clock := auth.NewFakeClock(time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC))
	hub := msync.NewHub()
	syncService := msync.NewService(store, hub, clock)
	files, err := attachments.NewService(store, &config.Config{DataDir: dir}, keys, nil, syncService, clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(files.WaitJobs)
	provider := ai.NewService(store, keys, true)
	noteService := notes.NewService(store, nil, syncService, clock)
	return testServices{Service: NewService(store, provider, files, noteService, hub, clock.Now),
		db: store, provider: provider, attachments: files, hub: hub}
}

func setupProvider(t *testing.T, svc testServices, handler http.HandlerFunc, chat, vision, stt string) *ai.Provider {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := svc.provider.CreateProvider(t.Context(), bob, ai.CreateProviderRequest{Name: "Mock provider", ProviderType: ai.OpenAICompatible,
		BaseURL: server.URL + "/v1", APIKey: fixtureKey, ChatModel: chat, VisionModel: vision, STTModel: stt, IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func createMoment(t *testing.T, svc *Service, owner string, req CreateMomentRequest) *Moment {
	t.Helper()
	moment, err := svc.CreateMoment(t.Context(), owner, req)
	if err != nil {
		t.Fatal(err)
	}
	return moment
}

func uploadPhoto(t *testing.T, svc testServices, owner string) (*attachments.AttachmentDTO, string) {
	t.Helper()
	var data bytes.Buffer
	photo := image.NewRGBA(image.Rect(0, 0, 2, 2))
	photo.SetRGBA(0, 0, color.RGBA{R: 250, B: 10, A: 255})
	if err := png.Encode(&data, photo); err != nil {
		t.Fatal(err)
	}
	attachment, err := svc.attachments.UploadDirect(t.Context(), owner, "photo.png", "image/png", bytes.NewReader(data.Bytes()), false)
	if err != nil {
		t.Fatal(err)
	}
	return attachment, "data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes())
}

func writeChat(w http.ResponseWriter, chunks ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range chunks {
		data, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", data)
		w.(http.Flusher).Flush()
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func requestBody(t *testing.T, r *http.Request) []byte {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fixtureKey {
		t.Error("unexpected AI chat route or authentication")
	}
	return body
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTenantIsolationAndSettings(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	prefs, err := svc.GetSettings(ctx, alice)
	if err != nil || prefs.CompanionName != "小念" || prefs.ParticleDensity != "medium" || !prefs.AutoExtractMemories || prefs.AIConfigured || prefs.STTConfigured {
		t.Fatalf("settings defaults: %+v, %v", prefs, err)
	}
	name, density, off := "小伴", "high", false
	prefs, err = svc.UpdateSettings(ctx, alice, UpdateSettingsRequest{CompanionName: &name, AutoExtractMemories: &off, ParticleDensity: &density})
	if err != nil || prefs.CompanionName != name || prefs.ParticleDensity != density || prefs.AutoExtractMemories {
		t.Fatalf("updated settings: %+v, %v", prefs, err)
	}
	prefs, err = svc.GetSettings(ctx, bob)
	if err != nil || prefs.CompanionName != "小念" || !prefs.AutoExtractMemories {
		t.Fatalf("settings leaked across owners: %+v, %v", prefs, err)
	}
	photo, _ := uploadPhoto(t, svc, alice)
	moment := createMoment(t, svc.Service, alice, CreateMomentRequest{Title: "Alice's moment", AttachmentID: &photo.ID})
	var upstreamCalls atomic.Int32
	setupProvider(t, svc, func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		requestBody(t, r)
		writeChat(w, "Alice's reply")
	}, "chat", "vision", "")
	message := ChatRequest{Content: "Alice's private message"}
	if _, err := svc.StreamChat(ctx, alice, moment.ID, message, nil, nil); err != nil {
		t.Fatal(err)
	}
	memory, err := svc.CreateManualMemory(ctx, alice, "Alice's private memory")
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.GetMoment(ctx, bob, moment.ID)
	assertError(t, err, ErrNotFound)
	_, err = svc.UpdateMoment(ctx, bob, moment.ID, UpdateMomentRequest{ExpectedRevision: moment.Revision, Title: &name})
	assertError(t, err, ErrNotFound)
	assertError(t, svc.DeleteMoment(ctx, bob, moment.ID), ErrNotFound)
	_, err = svc.StreamChat(ctx, bob, moment.ID, message, nil, nil)
	assertError(t, err, ErrNotFound)
	_, err = svc.GenerateDiary(ctx, bob, moment.ID, nil)
	assertError(t, err, ErrNotFound)
	_, err = svc.SaveDiaryAsNote(ctx, bob, moment.ID, "private-save")
	assertError(t, err, ErrNotFound)
	_, err = svc.CreateMoment(ctx, bob, CreateMomentRequest{AttachmentID: &photo.ID})
	assertError(t, err, ErrNotFound)
	assertError(t, svc.DeleteMemory(ctx, bob, memory.ID), ErrNotFound)
	if items, err := svc.ListMemories(ctx, bob); err != nil || len(items) != 0 {
		t.Fatalf("Bob saw private memories: %+v, %v", items, err)
	}
	if items, err := svc.ListMoments(ctx, bob, "", "", 0, ""); err != nil || len(items.Items) != 0 {
		t.Fatalf("Bob saw private moments: %+v, %v", items, err)
	}
	detail, err := svc.GetMoment(ctx, alice, moment.ID)
	if err != nil || detail.MessageCount != 2 || detail.Messages[0].Content != message.Content || detail.Messages[1].Content != "Alice's reply" || upstreamCalls.Load() != 1 {
		t.Fatalf("invalid Alice conversation or unexpected outbound request: %+v, %v", detail, err)
	}
	assertError(t, svc.attachments.DeleteAttachment(ctx, alice, photo.ID), nil)
	_, err = svc.CreateMoment(ctx, alice, CreateMomentRequest{AttachmentID: &photo.ID})
	assertError(t, err, ErrNotFound)
}

func TestPhotoGreetingPlainAndEncrypted(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	plain, expectedURI := uploadPhoto(t, svc, alice)
	if plain.EncryptionState != "plain" {
		t.Fatalf("fixture should be plaintext: %s", plain.EncryptionState)
	}
	if err := svc.db.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO instance_settings (key, value_json, updated_at_ms)
			VALUES ('attachment_policy', '{"encryption_enabled":true,"active_key_version":1}', 0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	encrypted, _ := uploadPhoto(t, svc, alice)
	if encrypted.EncryptionState != "encrypted" || encrypted.KeyVersion != 1 {
		t.Fatalf("fixture should be S9 encrypted: %+v", encrypted)
	}
	if _, err := svc.CreateManualMemory(ctx, alice, "I love sunset walks"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateManualMemory(ctx, bob, "Bob-only memory"); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	setupProvider(t, svc, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body := requestBody(t, r)
		if !bytes.Contains(body, []byte(expectedURI)) || !bytes.Contains(body, []byte(`"model":"vision"`)) ||
			!bytes.Contains(body, []byte("I love sunset walks")) || bytes.Contains(body, []byte("Bob-only memory")) {
			t.Error("greeting did not use authorized photo bytes and memories")
		}
		writeChat(w, "That looks lovely. ", "What stood out to you?")
	}, "chat", "vision", "")
	for _, attachment := range []*attachments.AttachmentDTO{plain, encrypted} {
		moment := createMoment(t, svc.Service, alice, CreateMomentRequest{Title: attachment.EncryptionState, AttachmentID: &attachment.ID})
		if moment.MessageCount != 1 || moment.AttachmentURL == nil || *moment.AttachmentURL != attachment.ContentURL {
			t.Fatalf("photo moment: %+v", moment)
		}
		msg := moment.Messages[0]
		if msg.Role != "assistant" || msg.InputMode != "photo_greeting" || msg.Seq != 1 || msg.Content != "That looks lovely. What stood out to you?" {
			t.Fatalf("invalid photo greeting: %+v", msg)
		}
		read, err := svc.GetMoment(ctx, alice, moment.ID)
		if err != nil || read.Messages[0].ID != msg.ID {
			t.Fatalf("greeting was not persisted: %+v, %v", read, err)
		}
	}
	off := false
	moment := createMoment(t, svc.Service, alice, CreateMomentRequest{AttachmentID: &plain.ID, TriggerPhotoGreeting: &off})
	if moment.MessageCount != 0 || requests.Load() != 2 {
		t.Fatalf("greeting opt-out or request count failed: %+v", moment)
	}
}

func TestChatExtractionReplayAndForget(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	var responses, extractions atomic.Int32
	const fact = "I collect postcards."
	setupProvider(t, svc, func(w http.ResponseWriter, r *http.Request) {
		body := requestBody(t, r)
		if bytes.Contains(body, []byte("Extract at most five")) {
			extractions.Add(1)
			writeChat(w, `[{"content":"Collects postcards","quote":"I collect postcards."},`,
				`{"content":"collects   postcards","quote":"I collect postcards."},`,
				`{"content":"Invented fact","quote":"never said"}]`)
			return
		}
		responses.Add(1)
		if !bytes.Contains(body, []byte(fact)) || !bytes.Contains(body, []byte("小念")) {
			t.Error("missing user message or companion context")
		}
		writeChat(w, "I like that. ", "Which postcard is your favorite?")
	}, "chat", "", "")
	moment := createMoment(t, svc.Service, alice, CreateMomentRequest{Title: "Postcards", MomentDate: "2026-11-22"})
	key := "message-001"
	req := ChatRequest{Content: fact, InputMode: "voice", ClientMessageID: &key}
	var delta strings.Builder
	var emitted []Memory
	result, err := svc.StreamChat(ctx, alice, moment.ID, req, func(text string) error { delta.WriteString(text); return nil },
		func(memory Memory) error { emitted = append(emitted, memory); return nil })
	if err != nil || result.AssistantMessage.Content != delta.String() || result.UserMessage.Seq != 1 || result.AssistantMessage.Seq != 2 ||
		result.UserMessage.InputMode != "voice" || len(result.ExtractedMemories) != 1 || len(emitted) != 1 {
		t.Fatalf("chat results: %+v, %v", result, err)
	}
	memory := emitted[0]
	if memory.SourceType != "auto_extracted" || memory.SourceMomentID == nil || *memory.SourceMomentID != moment.ID ||
		memory.SourceMomentTitle == nil || *memory.SourceMomentTitle != "Postcards" || memory.SourceMomentDate == nil ||
		*memory.SourceMomentDate != "2026-11-22" || memory.SourceQuote != fact {
		t.Fatalf("memory provenance: %+v", memory)
	}
	retry, err := svc.StreamChat(ctx, alice, moment.ID, req, nil, nil)
	if err != nil || retry.UserMessage.ID != result.UserMessage.ID || retry.AssistantMessage.ID != result.AssistantMessage.ID ||
		len(retry.ExtractedMemories) != 1 || retry.ExtractedMemories[0].ID != memory.ID || responses.Load() != 1 || extractions.Load() != 1 {
		t.Fatalf("duplicate client message did not replay: %+v, %v", retry, err)
	}
	_, err = svc.StreamChat(ctx, alice, moment.ID, ChatRequest{Content: "changed content", ClientMessageID: &key}, nil, nil)
	assertError(t, err, ErrIdempotencyConflict)
	var wg sync.WaitGroup
	secondKey := "message-002"
	req.ClientMessageID = &secondKey
	var results [2]*ChatResult
	for i := range results {
		wg.Go(func() {
			var err error
			results[i], err = svc.StreamChat(ctx, alice, moment.ID, req, nil, nil)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if results[0] == nil || results[1] == nil || results[0].AssistantMessage.ID != results[1].AssistantMessage.ID ||
		len(results[0].ExtractedMemories) != 0 || responses.Load() != 2 || extractions.Load() != 2 {
		t.Fatal("concurrent retries created duplicate turns or memories")
	}
	manual, err := svc.CreateManualMemory(ctx, alice, "   Also enjoys museums.   ")
	if err != nil || manual.Content != "Also enjoys museums." || manual.SourceType != "user_manual" || manual.SourceMomentID != nil {
		t.Fatalf("manual memory: %+v, %v", manual, err)
	}
	_, err = svc.CreateManualMemory(ctx, alice, strings.Repeat("念", 501))
	assertError(t, err, ErrValidation)
	items, err := svc.ListMemories(ctx, alice)
	if err != nil || len(items) != 2 || items[0].ID != memory.ID && items[1].ID != memory.ID {
		t.Fatalf("listed memories: %+v, %v", items, err)
	}
	for _, item := range items {
		if item.ID == memory.ID && (item.SourceMomentTitle == nil || *item.SourceMomentTitle != "Postcards" || item.SourceQuote != fact) {
			t.Fatalf("listed memory lost provenance: %+v", item)
		}
	}
	assertError(t, svc.DeleteMemory(ctx, alice, memory.ID), nil)
	assertError(t, svc.DeleteMemory(ctx, alice, memory.ID), ErrNotFound)
	remaining, err := svc.ListMemories(ctx, alice)
	if err != nil || len(remaining) != 1 || remaining[0].ID != manual.ID {
		t.Fatalf("forget did not hide extracted memory: %+v, %v", remaining, err)
	}
}

func TestDiarySaveAtomicAndIdempotent(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	photo, photoURI := uploadPhoto(t, svc, alice)
	var diaryCalls atomic.Int32
	setupProvider(t, svc, func(w http.ResponseWriter, r *http.Request) {
		body := requestBody(t, r)
		if bytes.Contains(body, []byte("first-person diary")) {
			diaryCalls.Add(1)
			if !bytes.Contains(body, []byte(photoURI)) || !bytes.Contains(body, []byte("I walked by the lake.")) || bytes.Contains(body, []byte("Assistant-only detail")) {
				t.Error("diary source did not use authorized photo and user dialogue")
			}
			writeChat(w, "# A lake walk\n\n", "I walked by the lake at dusk.")
			return
		}
		writeChat(w, "Assistant-only detail")
	}, "chat", "vision", "")
	off := false
	if _, err := svc.UpdateSettings(ctx, alice, UpdateSettingsRequest{AutoExtractMemories: &off}); err != nil {
		t.Fatal(err)
	}
	moment := createMoment(t, svc.Service, alice, CreateMomentRequest{Title: "At the lake", AttachmentID: &photo.ID, TriggerPhotoGreeting: &off})
	if _, err := svc.StreamChat(ctx, alice, moment.ID, ChatRequest{Content: "I walked by the lake."}, nil, nil); err != nil {
		t.Fatal(err)
	}
	var streamed strings.Builder
	diary, err := svc.GenerateDiary(ctx, alice, moment.ID, func(delta string) error { streamed.WriteString(delta); return nil })
	if err != nil || streamed.String() != "# A lake walk\n\nI walked by the lake at dusk." || diary.DiaryTitle != "A lake walk" ||
		diary.DiaryContent != "I walked by the lake at dusk." || diary.DiaryRevision != 1 || diary.Status != "diary_ready" {
		t.Fatalf("generated diary: %+v, %v", diary, err)
	}
	ownerHints, stopOwner := svc.hub.Subscribe(alice)
	defer stopOwner()
	otherHints, stopOther := svc.hub.Subscribe(bob)
	defer stopOther()
	var saves [2]*SaveDiaryResult
	var wg sync.WaitGroup
	for i := range saves {
		wg.Go(func() {
			var err error
			saves[i], err = svc.SaveDiaryAsNote(ctx, alice, moment.ID, "save-lake")
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if saves[0] == nil || saves[1] == nil || saves[0].NoteID != saves[1].NoteID || saves[0].AlreadySaved == saves[1].AlreadySaved {
		t.Fatalf("idempotent concurrent saves: %+v", saves)
	}
	saved := saves[0]
	if saved.Moment.Status != "saved" || saved.Moment.SavedNoteID == nil || *saved.Moment.SavedNoteID != saved.NoteID ||
		saved.Note.Visibility != "private" || saved.Note.Title != diary.DiaryTitle || !slices.Contains(saved.Note.Tags, "念念") ||
		!slices.Equal(saved.Note.AttachmentIDs, []string{photo.ID}) {
		t.Fatalf("saved diary, tag or attachment mismatch: moment=%+v note=%+v expected attachment=%s", saved.Moment, saved.Note, photo.ID)
	}
	var count int
	if err := svc.db.Reader().QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE owner_id = ? AND visibility = 'PRIVATE'`, alice).Scan(&count); err != nil || count != 1 {
		t.Fatalf("saved note count = %d: %v", count, err)
	}
	var seq int64
	if err := svc.db.Reader().QueryRowContext(ctx, `SELECT count(*), COALESCE(MAX(seq), 0) FROM sync_change_log
		WHERE owner_id = ? AND entity_type = 'note' AND entity_id = ? AND op = 'UPSERT' AND revision = 1`, alice, saved.NoteID).Scan(&count, &seq); err != nil || count != 1 {
		t.Fatalf("note sync log count = %d: %v", count, err)
	}
	select {
	case hint := <-ownerHints:
		if hint.Seq != seq || hint.EntityID != saved.NoteID || hint.Op != "upsert" {
			t.Fatalf("wrong sync hint: %+v", hint)
		}
	default:
		t.Fatal("missing owner sync hint")
	}
	select {
	case <-ownerHints:
		t.Fatal("replayed save emitted a duplicate wakeup")
	case <-otherHints:
		t.Fatal("private note sync hint leaked")
	default:
	}
	diary, err = svc.GenerateDiary(ctx, alice, moment.ID, nil)
	if err != nil || diary.Status != "saved" || diary.DiaryRevision != 2 || diaryCalls.Load() != 2 {
		t.Fatalf("regeneration did not preserve saved state: %+v, %v", diary, err)
	}
	other := createMoment(t, svc.Service, bob, CreateMomentRequest{})
	draft := "A privacy-scoped key."
	if _, err := svc.UpdateMoment(ctx, bob, other.ID, UpdateMomentRequest{ExpectedRevision: other.Revision, DiaryContent: &draft}); err != nil {
		t.Fatal(err)
	}
	if otherSave, err := svc.SaveDiaryAsNote(ctx, bob, other.ID, "save-lake"); err != nil || otherSave.NoteID == saved.NoteID {
		t.Fatalf("idempotency key was not tenant-scoped: %+v, %v", otherSave, err)
	}
	secondMoment := createMoment(t, svc.Service, alice, CreateMomentRequest{AttachmentID: &photo.ID, TriggerPhotoGreeting: &off})
	if _, err := svc.UpdateMoment(ctx, alice, secondMoment.ID, UpdateMomentRequest{ExpectedRevision: secondMoment.Revision, DiaryContent: &draft}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.SaveDiaryAsNote(ctx, alice, secondMoment.ID, "save-lake")
	assertError(t, err, ErrIdempotencyConflict)
	assertError(t, svc.attachments.DeleteAttachment(ctx, alice, photo.ID), nil)
	_, err = svc.SaveDiaryAsNote(ctx, alice, secondMoment.ID, "missing-photo")
	assertError(t, err, ErrNotFound)
	if err := svc.db.Reader().QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE owner_id = ?`, alice).Scan(&count); err != nil || count != 1 {
		t.Fatalf("failed save created a partial note: count=%d, %v", count, err)
	}
}

func TestMomentPaginationAndOptimisticLock(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	first := createMoment(t, svc.Service, alice, CreateMomentRequest{MomentDate: "2026-11-21", Title: "First"})
	second := createMoment(t, svc.Service, alice, CreateMomentRequest{MomentDate: "2026-11-22", Title: "Second"})
	createMoment(t, svc.Service, bob, CreateMomentRequest{MomentDate: "2026-11-25", Title: "Unrelated"})
	page, err := svc.ListMoments(ctx, alice, "calendar", "", 1, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != second.ID || page.NextCursor == nil {
		t.Fatalf("calendar page: %+v, %v", page, err)
	}
	follow, err := svc.ListMoments(ctx, alice, "calendar", "", 1, *page.NextCursor)
	if err != nil || len(follow.Items) != 1 || follow.Items[0].ID != first.ID || follow.NextCursor != nil {
		t.Fatalf("calendar cursor: %+v, %v", follow, err)
	}
	_, err = svc.ListMoments(ctx, alice, "recent", "", 1, *page.NextCursor)
	assertError(t, err, ErrValidation)
	draft := "A draft for the date filter."
	updated, err := svc.UpdateMoment(ctx, alice, first.ID, UpdateMomentRequest{ExpectedRevision: first.Revision, DiaryContent: &draft})
	if err != nil || updated.DiaryRevision != 1 || updated.Revision != first.Revision+1 || updated.Status != "diary_ready" {
		t.Fatalf("updated moment: %+v, %v", updated, err)
	}
	_, err = svc.UpdateMoment(ctx, alice, first.ID, UpdateMomentRequest{ExpectedRevision: first.Revision, DiaryContent: &draft})
	assertError(t, err, ErrRevisionConflict)
	filtered, err := svc.ListMoments(ctx, alice, "calendar", first.MomentDate, 10, "")
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].DiaryExcerpt != draft {
		t.Fatalf("calendar date filter: %+v, %v", filtered, err)
	}
	assertError(t, svc.DeleteMoment(ctx, alice, first.ID), nil)
	_, err = svc.GetMoment(ctx, alice, first.ID)
	assertError(t, err, ErrNotFound)
	remaining, err := svc.ListMoments(ctx, alice, "recent", "", 10, "")
	if err != nil || len(remaining.Items) != 1 || remaining.Items[0].ID != second.ID {
		t.Fatalf("deleted moment appeared in recent view: %+v, %v", remaining, err)
	}
}

func TestTranscribeAudioFallbackAndSuccess(t *testing.T) {
	t.Parallel()
	svc := setupNiannian(t)
	ctx := t.Context()
	audio := []byte("voice fixture")
	_, err := svc.TranscribeAudio(ctx, alice, "voice.ogg", "audio/ogg", audio)
	assertError(t, err, ai.ErrSTTNotConfigured)
	provider := setupProvider(t, svc, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Error("wrong transcription route or credentials")
		}
		file, meta, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil || !bytes.Equal(data, audio) || r.FormValue("model") != "whisper-1" || meta.Filename != "voice.ogg" || meta.Header.Get("Content-Type") != "audio/ogg" {
			t.Error("wrong audio or multipart metadata")
		}
		fmt.Fprint(w, `{"text":"今天很开心","language":"zh"}`)
	}, "", "", "whisper-1")
	settings, err := svc.GetSettings(ctx, alice)
	if err != nil || settings.AIConfigured || !settings.STTConfigured {
		t.Fatalf("speech availability: %+v, %v", settings, err)
	}
	result, err := svc.TranscribeAudio(ctx, alice, "voice.ogg", "audio/ogg", audio)
	if err != nil || result.Text != "今天很开心" || result.Language == nil || *result.Language != "zh" {
		t.Fatalf("transcription result: %+v, %v", result, err)
	}
	off := false
	if _, err := svc.provider.UpdateProvider(ctx, provider.ID, ai.UpdateProviderRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.TranscribeAudio(ctx, alice, "voice.ogg", "audio/ogg", audio)
	assertError(t, err, ai.ErrSTTNotConfigured)
}
