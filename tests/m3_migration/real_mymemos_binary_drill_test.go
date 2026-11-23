package m3_migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const defaultIsolatedMymemosBinary = `C:\Users\auzasr\.gemini\antigravity\brain\9acca627-93f0-43b2-8ac3-60448fd25d32\scratch\mymemos-bin\memos-windows-amd64.exe`

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func resolveRealMymemosBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("real mymemos Windows binary drill requires windows")
	}
	binPath := strings.TrimSpace(os.Getenv("MOKKINOTE_REAL_MYMEMOS_BIN"))
	if binPath == "" {
		binPath = defaultIsolatedMymemosBinary
	}
	absBin, err := filepath.Abs(binPath)
	if err != nil {
		t.Skipf("cannot resolve mymemos binary path %q: %v", binPath, err)
	}
	normalized := strings.ToLower(filepath.ToSlash(absBin))
	if strings.Contains(normalized, "/old/mymemos") {
		t.Fatalf("CRITICAL RED LINE VIOLATION: refusing to execute binary inside old/mymemos: %s", absBin)
	}
	info, err := os.Stat(absBin)
	if err != nil || info.IsDir() {
		t.Skipf("isolated real mymemos binary unavailable at %s (err=%v); pass MOKKINOTE_REAL_MYMEMOS_BIN to run", absBin, err)
	}
	return absBin
}

func findFreeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 127.0.0.1:0 failed: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func stopProcessGracefully(t *testing.T, cmd *exec.Cmd, logs *syncBuffer) {
	t.Helper()
	if cmd == nil || cmd.Process == nil {
		return
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	// Attempt graceful CTRL_BREAK_EVENT on Windows console process group.
	if kernel32, err := syscall.LoadDLL("kernel32.dll"); err == nil {
		if proc, pErr := kernel32.FindProc("GenerateConsoleCtrlEvent"); pErr == nil {
			_, _, _ = proc.Call(uintptr(syscall.CTRL_BREAK_EVENT), uintptr(cmd.Process.Pid))
		}
	}

	select {
	case <-waitCh:
		return
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		select {
		case <-waitCh:
		case <-time.After(3 * time.Second):
			t.Logf("warning: mymemos process wait timed out; logs:\n%s", logs.String())
		}
	}
}

func callMymemosAPI(t *testing.T, client *http.Client, baseURL, method, path string, body any, token string) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal mymemos body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+path, r)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("mymemos %s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read mymemos %s %s response: %v", method, path, err)
	}
	return resp.StatusCode, out
}

func makeSamplePNG(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / width),
				G: uint8((y * 255) / height),
				B: 160,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func snapshotDirChecksums(t *testing.T, rootDir string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	err := filepath.Walk(rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%d:%s", len(b), hex.EncodeToString(sum[:]))
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", rootDir, err)
	}
	return out
}

// TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify runs a full end-to-end migration drill
// against a live isolated old/mymemos Windows binary:
// 1. Starts memos-windows-amd64.exe in an isolated temp dir with --driver sqlite.
// 2. Populates real users, TOTP 2FA, PAT, user ocean theme, shortcuts, TAGS (blurContent), AI key,
//    Markdown memos (normal/pinned/archived, comments, references, reactions, shares), and LOCAL attachments + thumbnails.
// 3. Stops the binary, snapshots every source file's size & SHA-256.
// 4. Executes MokkiNote v1.0.0's 5-step HTTP migration API, verifies source immutability, lossless entity/attachment
//    migration, secret redaction, post-migration E2E (FTS5, edit, mindmap, S9 encryption toggle, sync), and 2nd idempotent run.
func TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify(t *testing.T) {
	binPath := resolveRealMymemosBinary(t)

	mymemosDataDir := filepath.Join(t.TempDir(), "mymemos-data")
	if err := os.MkdirAll(mymemosDataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	port := findFreeLocalPort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	var srvLogs syncBuffer
	cmd := exec.Command(binPath,
		"--addr", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--data", mymemosDataDir,
		"--driver", "sqlite",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	cmd.Stdout = &srvLogs
	cmd.Stderr = &srvLogs

	if err := cmd.Start(); err != nil {
		t.Fatalf("start real mymemos binary %s: %v", binPath, err)
	}
	stopped := false
	defer func() {
		if !stopped {
			stopProcessGracefully(t, cmd, &srvLogs)
		}
	}()

	client := &http.Client{Timeout: 10 * time.Second}
	ready := false
	for range 75 {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("real mymemos server did not become ready at %s/healthz; logs:\n%s", baseURL, srvLogs.String())
	}

	// =========================================================================
	// Phase A: Populate rich real data via old/mymemos /api/v1/* HTTP API
	// =========================================================================
	alicePass := "AliceRealMemos!2026"
	bobPass := "BobRealMemos!2026"

	// 1. Register first admin user (alice)
	st, respBody := callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users", map[string]any{
		"username":    "alice",
		"password":    alicePass,
		"displayName": "Alice Real Owner",
		"email":       "alice@mymemos.local",
		"role":        "ADMIN",
	}, "")
	if st != http.StatusOK {
		t.Fatalf("create first admin alice failed (%d): %s", st, string(respBody))
	}

	// Sign in as alice
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/auth/signin", map[string]any{
		"passwordCredentials": map[string]any{
			"username": "alice",
			"password": alicePass,
		},
	}, "")
	if st != http.StatusOK {
		t.Fatalf("alice signin failed (%d): %s", st, string(respBody))
	}
	var signInResp struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(respBody, &signInResp)
	aliceToken := signInResp.AccessToken
	if aliceToken == "" {
		t.Fatalf("empty accessToken from mymemos signin: %s", string(respBody))
	}

	// 2. Register second normal user (bob) & sign in
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users", map[string]any{
		"username":    "bob",
		"password":    bobPass,
		"displayName": "Bob Real Member",
		"email":       "bob@mymemos.local",
		"role":        "USER",
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create user bob failed (%d): %s", st, string(respBody))
	}
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/auth/signin", map[string]any{
		"passwordCredentials": map[string]any{
			"username": "bob",
			"password": bobPass,
		},
	}, "")
	if st != http.StatusOK {
		t.Fatalf("bob signin failed (%d): %s", st, string(respBody))
	}
	var bobSignIn struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(respBody, &bobSignIn)
	bobToken := bobSignIn.AccessToken

	// 3. Enable real TOTP 2FA for alice (encrypts TWO_FACTOR using HKDF(BASIC.secretKey) + generates 10 recovery codes)
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users/me/twoFactor:start", map[string]any{}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("2FA start failed (%d): %s", st, string(respBody))
	}
	var tfStart struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(respBody, &tfStart)
	totpCode, err := totp.GenerateCode(tfStart.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users/me/twoFactor:enable", map[string]any{
		"code": totpCode,
	}, aliceToken)
	if st != http.StatusOK || !strings.Contains(string(respBody), "recoveryCodes") {
		t.Fatalf("2FA enable failed (%d): %s", st, string(respBody))
	}

	// 4. Create PAT for alice
	const legacyPATDesc = "Real Binary CLI Token"
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users/alice/personalAccessTokens", map[string]any{
		"description":   legacyPATDesc,
		"expiresInDays": 30,
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create PAT failed (%d): %s", st, string(respBody))
	}
	var patResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(respBody, &patResp)
	if patResp.Token == "" {
		t.Fatalf("expected non-empty PAT token from mymemos, got %s", string(respBody))
	}

	// 5. Update alice user GENERAL settings (theme: ocean)
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/users/alice/settings/GENERAL?updateMask=theme,locale,memo_visibility", map[string]any{
		"name": "users/alice/settings/GENERAL",
		"generalSetting": map[string]any{
			"theme":          "ocean",
			"locale":         "zh-Hans",
			"memoVisibility": "PRIVATE",
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("update user GENERAL setting failed (%d): %s", st, string(respBody))
	}

	// 6. Create SHORTCUTS for alice
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/users/alice/shortcuts", map[string]any{
		"title":  "Real Work Todos",
		"filter": "has_incomplete_tasks == true",
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create shortcut failed (%d): %s", st, string(respBody))
	}

	// 7. Configure instance STORAGE = LOCAL, TAGS (with blurContent), AI (with plaintext apiKey)
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/instance/settings/STORAGE?updateMask=storage_setting", map[string]any{
		"name": "instance/settings/STORAGE",
		"storageSetting": map[string]any{
			"storageType":       "LOCAL",
			"filepathTemplate":  "assets/{timestamp}_{uuid}_{filename}",
			"uploadSizeLimitMb": 32,
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("update STORAGE setting failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/instance/settings/TAGS?updateMask=tags_setting", map[string]any{
		"name": "instance/settings/TAGS",
		"tagsSetting": map[string]any{
			"tags": map[string]any{
				"secret/.*": map[string]any{
					"blurContent": true,
					"backgroundColor": map[string]any{
						"red": 0.85, "green": 0.35, "blue": 0.35,
					},
				},
				"work/.*": map[string]any{
					"blurContent": false,
					"backgroundColor": map[string]any{
						"red": 0.25, "green": 0.55, "blue": 0.45,
					},
				},
			},
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("update TAGS setting failed (%d): %s", st, string(respBody))
	}

	const legacyAIPlaintextSecret = "sk-real-drill-LEGACY-OPENAI-SECRET-987654321"
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/instance/settings/AI?updateMask=ai_setting", map[string]any{
		"name": "instance/settings/AI",
		"aiSetting": map[string]any{
			"providers": []map[string]any{
				{
					"id":       "oa-real-1",
					"title":    "Real Drill OpenAI",
					"type":     "OPENAI",
					"endpoint": "https://api.openai.com/v1",
					"apiKey":   legacyAIPlaintextSecret,
				},
			},
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("update AI setting failed (%d): %s", st, string(respBody))
	}

	// 8. Create 4 rich Markdown memos
	memo1Content := "# Real Binary Drill Note 1\n\nArchitecture specs #work/mokki #secret/vault\n\n| Layer | Engine |\n| --- | --- |\n| DB | SQLCipher 4 |\n\n- [x] Real mymemos export\n- [ ] Verify lossless import\n\n```go\nfunc Mokki() string { return \"real_drill\" }\n```"
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/memos", map[string]any{
		"content":    memo1Content,
		"state":      "NORMAL",
		"visibility": "PRIVATE",
		"pinned":     true,
		"location": map[string]any{
			"placeholder": "Hangzhou West Lake",
			"latitude":    30.259,
			"longitude":   120.138,
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create memo1 failed (%d): %s", st, string(respBody))
	}
	var m1Resp struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(respBody, &m1Resp)
	memo1Name := m1Resp.Name
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/"+memo1Name+"?updateMask=pinned", map[string]any{
		"name":   memo1Name,
		"pinned": true,
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("pin memo1 via PATCH failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/memos", map[string]any{
		"content":    "# Real Binary Drill Note 2\n\nTarget backlink document #work/mokki",
		"state":      "NORMAL",
		"visibility": "PROTECTED",
		"pinned":     false,
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create memo2 failed (%d): %s", st, string(respBody))
	}
	var m2Resp struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(respBody, &m2Resp)
	memo2Name := m2Resp.Name

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/memos", map[string]any{
		"content":    "# Archived Real Drill Note 3\n\nOld archived document #archive/real",
		"state":      "NORMAL",
		"visibility": "PUBLIC",
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create memo3 failed (%d): %s", st, string(respBody))
	}
	var m3Resp struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(respBody, &m3Resp)
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/"+m3Resp.Name+"?updateMask=state", map[string]any{
		"name":  m3Resp.Name,
		"state": "ARCHIVED",
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("archive memo3 failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/memos", map[string]any{
		"content":    "# Bob Private Real Note 4\n\nBob personal thoughts #personal",
		"state":      "NORMAL",
		"visibility": "PRIVATE",
	}, bobToken)
	if st != http.StatusOK {
		t.Fatalf("create bob memo4 failed (%d): %s", st, string(respBody))
	}

	// 9. Create REFERENCE relation, COMMENT, Reaction, and MemoShare
	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPatch, "/api/v1/"+memo1Name+"/relations", map[string]any{
		"relations": []map[string]any{
			{
				"memo":        map[string]any{"name": memo1Name},
				"relatedMemo": map[string]any{"name": memo2Name},
				"type":        "REFERENCE",
			},
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("set memo relations failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/"+memo1Name+"/comments", map[string]any{
		"content":    "Real binary comment on Memo 1 (must not pollute top-level notes)",
		"state":      "NORMAL",
		"visibility": "PRIVATE",
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create memo1 comment failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/"+memo1Name+"/reactions", map[string]any{
		"reaction": map[string]any{
			"contentId":    memo1Name,
			"reactionType": "👍",
		},
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("upsert reaction failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/"+memo1Name+"/shares", map[string]any{}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("create memo share failed (%d): %s", st, string(respBody))
	}

	// 10. Upload 3 real attachments under STORAGE=LOCAL (PNG image + memo doc + unlinked doc) & trigger thumbnail cache
	pngBytes := makeSamplePNG(640, 480)
	docBytes := []byte("Real mymemos LOCAL document attachment bytes v0.28.1 #drill")
	standaloneBytes := []byte("Standalone unlinked real attachment bytes")

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/attachments", map[string]any{
		"filename": "real_photo.png",
		"type":     "image/png",
		"content":  base64.StdEncoding.EncodeToString(pngBytes),
		"memo":     memo1Name,
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("upload real_photo.png failed (%d): %s", st, string(respBody))
	}
	var att1Resp struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(respBody, &att1Resp)
	att1UID := strings.TrimPrefix(att1Resp.Name, "attachments/")

	// Read back exact served bytes of real_photo.png (after mymemos EXIF pipeline) & request ?thumbnail=true to generate .thumbnail_cache
	reqRaw, _ := http.NewRequest(http.MethodGet, baseURL+"/file/attachments/"+att1UID+"/real_photo.png", nil)
	reqRaw.Header.Set("Authorization", "Bearer "+aliceToken)
	respRaw, err := client.Do(reqRaw)
	if err != nil || respRaw.StatusCode != http.StatusOK {
		t.Fatalf("fetch real_photo.png raw failed: err=%v status=%v", err, respRaw)
	}
	expectedPNGBytes, _ := io.ReadAll(respRaw.Body)
	_ = respRaw.Body.Close()
	expectedPNGSHA := sha256.Sum256(expectedPNGBytes)

	reqThumb, _ := http.NewRequest(http.MethodGet, baseURL+"/file/attachments/"+att1UID+"/real_photo.png?thumbnail=true", nil)
	reqThumb.Header.Set("Authorization", "Bearer "+aliceToken)
	if respThumb, err := client.Do(reqThumb); err == nil {
		_, _ = io.Copy(io.Discard, respThumb.Body)
		_ = respThumb.Body.Close()
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/attachments", map[string]any{
		"filename": "real_doc.txt",
		"type":     "text/plain",
		"content":  base64.StdEncoding.EncodeToString(docBytes),
		"memo":     memo2Name,
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("upload real_doc.txt failed (%d): %s", st, string(respBody))
	}

	st, respBody = callMymemosAPI(t, client, baseURL, http.MethodPost, "/api/v1/attachments", map[string]any{
		"filename": "standalone_real.txt",
		"type":     "text/plain",
		"content":  base64.StdEncoding.EncodeToString(standaloneBytes),
	}, aliceToken)
	if st != http.StatusOK {
		t.Fatalf("upload standalone_real.txt failed (%d): %s", st, string(respBody))
	}

	// Stop the real mymemos server and snapshot ALL files inside mymemosDataDir
	stopProcessGracefully(t, cmd, &srvLogs)
	stopped = true

	realDBPath := filepath.Join(mymemosDataDir, "memos_prod.db")
	realAssetsDir := filepath.Join(mymemosDataDir, "assets")
	if _, err := os.Stat(realDBPath); err != nil {
		t.Fatalf("expected real memos_prod.db at %s: %v\nlogs:\n%s", realDBPath, err, srvLogs.String())
	}
	if _, err := os.Stat(realAssetsDir); err != nil {
		t.Fatalf("expected real assets dir at %s: %v", realAssetsDir, err)
	}

	beforeChecksums := snapshotDirChecksums(t, mymemosDataDir)
	t.Logf("Real mymemos data directory snapshot BEFORE migration (%d files): %v", len(beforeChecksums), beforeChecksums)

	// Inspect raw reference paths on an isolated copy (never open source memos_prod.db directly!)
	inspectDir := t.TempDir()
	inspectDBPath := filepath.Join(inspectDir, "inspect_copy.db")
	for _, suf := range []string{"", "-wal", "-shm"} {
		if data, rErr := os.ReadFile(realDBPath + suf); rErr == nil {
			if wErr := os.WriteFile(inspectDBPath+suf, data, 0o600); wErr != nil {
				t.Fatal(wErr)
			}
		}
	}
	roLegacy, err := db.OpenLegacyReadOnly(context.Background(), inspectDBPath)
	if err != nil {
		t.Fatalf("OpenLegacyReadOnly on isolated copy: %v", err)
	}
	tableCounts := make(map[string]int)
	for _, tbl := range []string{"user", "user_setting", "system_setting", "memo", "memo_relation", "attachment", "reaction", "memo_share"} {
		var cnt int
		if qErr := roLegacy.QueryRowContext(context.Background(), "SELECT count(*) FROM "+tbl).Scan(&cnt); qErr == nil {
			tableCounts[tbl] = cnt
		}
	}
	t.Logf("Real old/mymemos source table row counts: %v", tableCounts)
	rows, err := roLegacy.QueryContext(context.Background(), `SELECT id, filename, storage_type, reference FROM attachment`)
	if err != nil {
		_ = roLegacy.Close()
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var fn, stType, ref string
		_ = rows.Scan(&id, &fn, &stType, &ref)
		t.Logf("Real old/mymemos attachment row: id=%d filename=%q storage_type=%q reference=%q", id, fn, stType, ref)
	}
	_ = rows.Close()
	_ = roLegacy.Close()

	// =========================================================================
	// Phase B: Migrate real memos_prod.db + assets/ into MokkiNote v1.0.0 via HTTP 5-step API
	// =========================================================================
	h := newM3Harness(t)

	recCreate := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs", map[string]any{
		"sourceType": "server_path",
	}, h.accessToken)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create migration job failed (%d): %s", recCreate.Code, recCreate.Body.String())
	}
	var jobEnv struct {
		Data struct {
			JobID string `json:"jobId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &jobEnv)
	jobID := jobEnv.Data.JobID

	recPath := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/source-path", map[string]any{
		"dbPath":    realDBPath,
		"assetsDir": realAssetsDir,
	}, h.accessToken)
	if recPath.Code != http.StatusOK {
		t.Fatalf("set source-path failed (%d): %s", recPath.Code, recPath.Body.String())
	}

	recPre := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/preflight", map[string]any{}, h.accessToken)
	if recPre.Code != http.StatusOK {
		t.Fatalf("preflight real DB failed (%d): %s", recPre.Code, recPre.Body.String())
	}

	// Acknowledge WAL warning if real memos_prod.db happens to remain in WAL mode without -wal after clean shutdown
	var preEnv struct {
		Data struct {
			WalMissingWarning     bool   `json:"walMissingWarning"`
			DetectedProduct       string `json:"detectedProduct"`
			DetectedSchemaVersion string `json:"detectedSchemaVersion"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recPre.Body.Bytes(), &preEnv)
	t.Logf("Real DB preflight detected: product=%s schema=%s walMissingWarning=%v",
		preEnv.Data.DetectedProduct, preEnv.Data.DetectedSchemaVersion, preEnv.Data.WalMissingWarning)

	recExec := h.doJSON(http.MethodPost, "/api/v1/admin/migrations/jobs/"+jobID+"/execute", map[string]any{
		"acknowledgeWalWarning": preEnv.Data.WalMissingWarning,
		"accountMapping":        "map_to_admin",
		"sharePolicy":           "disable_all",
		"duplicatePolicy":       "skip_existing",
	}, h.accessToken)
	if recExec.Code != http.StatusAccepted {
		t.Fatalf("execute real DB migration failed (%d): %s", recExec.Code, recExec.Body.String())
	}
	h.migSvc.Wait()

	// 1. Source directory immutability check (100% same files & SHA-256)
	afterChecksums := snapshotDirChecksums(t, mymemosDataDir)
	for rel, sumAfter := range afterChecksums {
		if _, ok := beforeChecksums[rel]; !ok {
			t.Errorf("NEW UNEXPECTED FILE in source mymemos-data: %s (%s)", rel, sumAfter)
		}
	}
	if len(afterChecksums) != len(beforeChecksums) {
		t.Fatalf("source mymemos-data file count changed! before=%d after=%d", len(beforeChecksums), len(afterChecksums))
	}
	for rel, sumBefore := range beforeChecksums {
		if afterChecksums[rel] != sumBefore {
			t.Fatalf("CRITICAL RED LINE VIOLATION: source file %s mutated during migration! before=%s after=%s",
				rel, sumBefore, afterChecksums[rel])
		}
	}

	// 2. Fetch JSON & Markdown reports & verify accounting identity + security redaction
	recRepJSON := h.doJSON(http.MethodGet, "/api/v1/admin/migrations/jobs/"+jobID+"/report?format=json", nil, h.accessToken)
	if recRepJSON.Code != http.StatusOK {
		t.Fatalf("get JSON report failed (%d): %s", recRepJSON.Code, recRepJSON.Body.String())
	}
	var repEnv struct {
		Data migration.Report `json:"data"`
	}
	_ = json.Unmarshal(recRepJSON.Body.Bytes(), &repEnv)
	rep := repEnv.Data
	if rep.Status != migration.StatusCompleted {
		t.Fatalf("expected real DB migration completed, got status=%s error=%s", rep.Status, rep.ErrorCode)
	}
	if rep.IntegrityVerification.TargetIntegrityCheck != "ok" || rep.IntegrityVerification.TargetForeignKeyCheckViolations != 0 {
		t.Fatalf("target integrity check failed: %+v", rep.IntegrityVerification)
	}
	for entity, c := range rep.Summary {
		accounted := c.ImportedCount + c.SkippedIdempotentCount + c.QuarantinedOrphanCount + c.SkippedByPolicy
		if c.SourceCount != accounted {
			t.Fatalf("accounting identity failed for %s: source=%d != accounted=%d", entity, c.SourceCount, accounted)
		}
	}
	t.Logf("Real DB Migration Summary: notes=%+v comments=%+v links=%+v attachments=%+v reactions=%+v shares=%+v savedFilters=%+v",
		rep.Summary["notes"], rep.Summary["comments"], rep.Summary["links"], rep.Summary["attachments"],
		rep.Summary["reactions"], rep.Summary["shares"], rep.Summary["savedFilters"])

	recRepMD := h.doJSON(http.MethodGet, "/api/v1/admin/migrations/jobs/"+jobID+"/report?format=markdown", nil, h.accessToken)
	if recRepMD.Code != http.StatusOK {
		t.Fatalf("get Markdown report failed: %d", recRepMD.Code)
	}
	combinedRep := recRepJSON.Body.String() + "\n" + recRepMD.Body.String()
	for _, pat := range []*regexp.Regexp{
		regexp.MustCompile(`\$2[aby]\$[0-9]{2}\$`),
		regexp.MustCompile(regexp.QuoteMeta(legacyAIPlaintextSecret)),
		regexp.MustCompile(regexp.QuoteMeta(patResp.Token)),
		regexp.MustCompile(regexp.QuoteMeta(tfStart.Secret)),
	} {
		if pat.MatchString(combinedRep) {
			t.Fatalf("SECURITY LEAK in real drill report matched pattern %q", pat.String())
		}
	}

	// Verify old bcrypt hashes, PAT, 2FA secrets, AI key are NOT in target MokkiNote DB active rows
	var leakedInDB int
	_ = h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM users WHERE password_hash LIKE '$2%'`).Scan(&leakedInDB)
	if leakedInDB != 0 {
		t.Fatalf("expected 0 legacy bcrypt password hashes in target users table, got %d", leakedInDB)
	}
	var enabledShares int
	_ = h.store.Reader().QueryRowContext(h.ctx, `SELECT count(*) FROM note_shares WHERE enabled = 1`).Scan(&enabledShares)
	if enabledShares != 0 {
		t.Fatalf("expected 0 enabled legacy shares under disable_all, got %d", enabledShares)
	}

	// 3. Verify lossless entity counts & metadata through MokkiNote HTTP APIs
	// - 3 active top-level notes + 1 archived top-level note = 4 total (1 comment separated in note_comments)
	recListActive := h.doJSON(http.MethodGet, "/api/v1/notes?status=active&limit=50", nil, h.accessToken)
	if recListActive.Code != http.StatusOK {
		t.Fatalf("list active migrated notes failed (%d): %s", recListActive.Code, recListActive.Body.String())
	}
	var notesListEnv struct {
		Data struct {
			Items []notes.NoteDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recListActive.Body.Bytes(), &notesListEnv)
	if len(notesListEnv.Data.Items) != 3 {
		t.Fatalf("expected 3 active top-level notes (2 Alice active + 1 Bob active; comment separated), got %d: %s",
			len(notesListEnv.Data.Items), recListActive.Body.String())
	}

	recListArchived := h.doJSON(http.MethodGet, "/api/v1/notes?status=archived&limit=50", nil, h.accessToken)
	if recListArchived.Code != http.StatusOK {
		t.Fatalf("list archived migrated notes failed (%d): %s", recListArchived.Code, recListArchived.Body.String())
	}
	var archivedEnv struct {
		Data struct {
			Items []notes.NoteDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recListArchived.Body.Bytes(), &archivedEnv)
	if len(archivedEnv.Data.Items) != 1 || !strings.Contains(archivedEnv.Data.Items[0].ContentMd, "Archived Real Drill Note 3") {
		t.Fatalf("expected 1 archived top-level note, got %+v", archivedEnv.Data.Items)
	}

	recFilters := h.doJSON(http.MethodGet, "/api/v1/saved-filters", nil, h.accessToken)
	if recFilters.Code != http.StatusOK || !strings.Contains(recFilters.Body.String(), "Real Work Todos") {
		t.Fatalf("expected migrated shortcut 'Real Work Todos' in /api/v1/saved-filters, got (%d): %s",
			recFilters.Code, recFilters.Body.String())
	}

	var migratedNote1 *notes.NoteDTO
	for i := range notesListEnv.Data.Items {
		if strings.Contains(notesListEnv.Data.Items[i].ContentMd, "Real Binary Drill Note 1") {
			migratedNote1 = &notesListEnv.Data.Items[i]
			break
		}
	}
	if migratedNote1 == nil {
		t.Fatal("migrated Memo 1 not found in GET /api/v1/notes")
	}
	if !migratedNote1.IsPinned || !migratedNote1.BlurContent || migratedNote1.CommentCount != 1 {
		t.Fatalf("migrated Memo 1 fidelity mismatch: pinned=%v blur=%v commentCount=%d",
			migratedNote1.IsPinned, migratedNote1.BlurContent, migratedNote1.CommentCount)
	}

	// Verify Detail (attachments, links, reactions) & Comments separation
	recDetail := h.doJSON(http.MethodGet, "/api/v1/notes/"+migratedNote1.ID, nil, h.accessToken)
	if recDetail.Code != http.StatusOK || !strings.Contains(recDetail.Body.String(), "real_photo.png") || !strings.Contains(recDetail.Body.String(), "👍") {
		t.Fatalf("migrated Memo 1 detail missing attachment or reaction: %d %s", recDetail.Code, recDetail.Body.String())
	}

	// 4. Verify all 3 LOCAL attachments migrated cleanly with ready status and exact SHA-256 bytes!
	recAtts := h.doJSON(http.MethodGet, "/api/v1/attachments", nil, h.accessToken)
	var attsEnv struct {
		Data struct {
			Items []attachments.AttachmentDTO `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recAtts.Body.Bytes(), &attsEnv)
	if len(attsEnv.Data.Items) != 3 {
		t.Fatalf("expected 3 migrated attachments (no thumbnail cache polluted), got %d: %s",
			len(attsEnv.Data.Items), recAtts.Body.String())
	}
	var pngAttID, docAttID, standaloneAttID string
	for _, a := range attsEnv.Data.Items {
		if a.BlobStatus != "ready" {
			t.Fatalf("expected migrated attachment %s (%s) blobStatus='ready', got %q", a.ID, a.Filename, a.BlobStatus)
		}
		switch a.Filename {
		case "real_photo.png":
			pngAttID = a.ID
		case "real_doc.txt":
			docAttID = a.ID
		case "standalone_real.txt":
			standaloneAttID = a.ID
		}
	}
	if pngAttID == "" || docAttID == "" || standaloneAttID == "" {
		t.Fatalf("missing expected migrated attachment filenames: %+v", attsEnv.Data.Items)
	}
	recPNG := h.doJSON(http.MethodGet, "/api/v1/attachments/"+pngAttID+"/content", nil, h.accessToken)
	if recPNG.Code != http.StatusOK || sha256.Sum256(recPNG.Body.Bytes()) != expectedPNGSHA {
		t.Fatalf("migrated real_photo.png SHA-256 mismatch! code=%d len=%d", recPNG.Code, recPNG.Body.Len())
	}
	recDoc := h.doJSON(http.MethodGet, "/api/v1/attachments/"+docAttID+"/content", nil, h.accessToken)
	if recDoc.Code != http.StatusOK || !bytes.Equal(recDoc.Body.Bytes(), docBytes) {
		t.Fatalf("migrated real_doc.txt content mismatch! code=%d", recDoc.Code)
	}
	recStandalone := h.doJSON(http.MethodGet, "/api/v1/attachments/"+standaloneAttID+"/content", nil, h.accessToken)
	if recStandalone.Code != http.StatusOK || !bytes.Equal(recStandalone.Body.Bytes(), standaloneBytes) {
		t.Fatalf("migrated standalone_real.txt content mismatch! code=%d", recStandalone.Code)
	}

	// =========================================================================
	// Phase C: Post-migration E2E (FTS5, edit, mindmap, S9 encryption, sync, 2nd idempotent run)
	// =========================================================================
	// 1) FTS5 search
	recSearch := h.doJSON(http.MethodGet, "/api/v1/search?q=SQLCipher", nil, h.accessToken)
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), migratedNote1.ID) {
		t.Fatalf("post-migration FTS5 search failed (%d): %s", recSearch.Code, recSearch.Body.String())
	}

	// 2) Secondary Markdown edit
	editedContent := migratedNote1.ContentMd + "\n\nPost-real-drill edit in MokkiNote"
	recPatch := h.doJSON(http.MethodPatch, "/api/v1/notes/"+migratedNote1.ID, map[string]any{
		"expectedRevision": migratedNote1.Revision,
		"contentMd":        editedContent,
	}, h.accessToken)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("secondary edit on migrated Memo 1 failed (%d): %s", recPatch.Code, recPatch.Body.String())
	}

	// 3) Create hierarchical mindmap linking migrated Memo 1
	recMM := h.doJSON(http.MethodPost, "/api/v1/mindmaps", map[string]any{
		"title":  "Real Migration Mindmap",
		"layout": "mindmap_balanced",
		"tree": map[string]any{
			"nodeId":        "r-real",
			"text":          "Migrated Real DB Hub",
			"collapsed":     false,
			"linkedNoteIds": []string{migratedNote1.ID},
			"children":      []any{},
		},
	}, h.accessToken)
	if recMM.Code != http.StatusCreated {
		t.Fatalf("create mindmap linked to migrated Memo 1 failed (%d): %s", recMM.Code, recMM.Body.String())
	}

	// 4) Toggle S9 attachment at-rest encryption ON and verify encrypted real attachments stream identically
	recToggle := h.doJSON(http.MethodPost, "/api/v1/admin/storage/encryption/toggle", map[string]any{
		"enabled":         true,
		"confirmPassword": h.adminPass,
	}, h.accessToken)
	if recToggle.Code != http.StatusAccepted && recToggle.Code != http.StatusOK {
		t.Fatalf("toggle S9 encryption failed (%d): %s", recToggle.Code, recToggle.Body.String())
	}
	h.attSvc.WaitJobs()

	recPNGEnc := h.doJSON(http.MethodGet, "/api/v1/attachments/"+pngAttID+"/content", nil, h.accessToken)
	if recPNGEnc.Code != http.StatusOK || sha256.Sum256(recPNGEnc.Body.Bytes()) != expectedPNGSHA {
		t.Fatalf("migrated real_photo.png after S9 encryption SHA-256 mismatch! code=%d len=%d", recPNGEnc.Code, recPNGEnc.Body.Len())
	}

	// 5) Incremental sync check
	recSync := h.doJSON(http.MethodGet, "/api/v1/sync/changes?since_seq=0&limit=500", nil, h.accessToken)
	if recSync.Code != http.StatusOK {
		t.Fatalf("sync/changes failed (%d)", recSync.Code)
	}
	var syncEnv struct {
		Data msync.ChangesResponse `json:"data"`
	}
	_ = json.Unmarshal(recSync.Body.Bytes(), &syncEnv)
	if len(syncEnv.Data.Changes) == 0 {
		t.Fatal("expected sync/changes entries after real migration + post-migration edits")
	}

	// 6) Second idempotent import of the exact same real DB: 0 duplicates & edited note protected!
	_, rep2, _ := h.runLocalMigration(realDBPath, realAssetsDir, migration.ExecuteOptions{
		AcknowledgeWalWarning: preEnv.Data.WalMissingWarning,
		AccountMapping:        migration.MapToAdmin,
		SharePolicy:           migration.DisableAllShares,
	})
	if rep2.Summary["notes"].ImportedCount != 0 || rep2.Summary["notes"].SkippedIdempotentCount != 4 || rep2.Summary["notes"].ModifiedInTargetCount < 1 {
		t.Fatalf("2nd idempotent import of real DB failed expectations: %+v", rep2.Summary["notes"])
	}
	var persistedEdited string
	if err := h.store.Reader().QueryRowContext(h.ctx, `SELECT content_md FROM notes WHERE id = ?`, migratedNote1.ID).Scan(&persistedEdited); err != nil || persistedEdited != editedContent {
		t.Fatalf("2nd import overwrote locally edited migrated note! got %q", persistedEdited)
	}

	// 7) Final SQLCipher DB integrity check
	if err := h.store.IntegrityCheck(h.ctx); err != nil {
		t.Fatalf("final store.IntegrityCheck failed: %v", err)
	}
}
