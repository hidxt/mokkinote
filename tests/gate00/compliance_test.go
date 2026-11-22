package gate00

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const ExpectedAppPngSHA256 = "0448579f991d3d06db92a13c7ceeaa1275ce1336958760b2d1d9e02254a4da6a"

func findWorkspaceRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// mokkinote/tests/gate00 -> workspace root is 3 levels up
	root := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "mokkinote", "app.png")); err != nil {
		t.Fatalf("failed to locate workspace root at %s: %v", root, err)
	}
	return root
}

// TestGate01_OldRepositoriesStrictlyReadOnly verifies GATE-01:
// old/mymemos and old/chouchou must have zero modified, deleted, or untracked files.
func TestGate01_OldRepositoriesStrictlyReadOnly(t *testing.T) {
	root := findWorkspaceRoot(t)
	for _, repo := range []string{
		filepath.Join(root, "old", "mymemos"),
		filepath.Join(root, "old", "chouchou"),
	} {
		cmd := exec.Command("git", "--no-optional-locks", "-C", repo, "status", "--porcelain")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git status failed on %s: %v (%s)", repo, err, string(out))
		}
		if strings.TrimSpace(string(out)) != "" {
			t.Fatalf("CRITICAL RED LINE VIOLATION (GATE-01): %s has local changes or untracked files:\n%s", repo, string(out))
		}
	}
}

// TestGate02_AppPngIntegrityAndDerivedIcons verifies GATE-02:
// mokkinote/app.png must remain byte-for-byte identical to its locked SHA-256,
// and derived branding icons in mokkinote/web/public/icons/ must exist and be non-empty.
func TestGate02_AppPngIntegrityAndDerivedIcons(t *testing.T) {
	root := findWorkspaceRoot(t)
	appPngPath := filepath.Join(root, "mokkinote", "app.png")
	b, err := os.ReadFile(appPngPath)
	if err != nil {
		t.Fatalf("read %s: %v", appPngPath, err)
	}
	if len(b) != 707927 {
		t.Fatalf("app.png byte size changed: got %d, want 707927", len(b))
	}
	sum := sha256.Sum256(b)
	gotHash := strings.ToLower(hex.EncodeToString(sum[:]))
	if gotHash != ExpectedAppPngSHA256 {
		t.Fatalf("CRITICAL RED LINE VIOLATION (GATE-02): app.png SHA-256 mismatch: got %s, want %s", gotHash, ExpectedAppPngSHA256)
	}

	iconsDir := filepath.Join(root, "mokkinote", "web", "public", "icons")
	requiredIcons := []string{
		"favicon.ico",
		"favicon-16x16.png",
		"favicon-32x32.png",
		"favicon-48x48.png",
		"apple-touch-icon.png",
		"pwa-192x192.png",
		"pwa-512x512.png",
		"pwa-maskable-512x512.png",
		"logo-64.png",
		"logo-128.png",
		"logo-256.png",
	}
	for _, icon := range requiredIcons {
		p := filepath.Join(iconsDir, icon)
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 {
			t.Fatalf("derived branding icon %s missing or empty: err=%v", p, err)
		}
	}
}

// TestGate03_ZeroSensitiveFilesTrackedOrUnignored verifies GATE-03 / SECURITY.md S17:
// No *.db, *.sqlite*, *-wal, *-shm, *.key, *.pem, key-manifest*.json, or .env* files may be tracked or unignored in mokkinote.
func TestGate03_ZeroSensitiveFilesTrackedOrUnignored(t *testing.T) {
	root := findWorkspaceRoot(t)
	mokkiRepo := filepath.Join(root, "mokkinote")

	cmd := exec.Command("git", "--no-optional-locks", "-C", mokkiRepo, "status", "--porcelain")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status on mokkinote failed: %v (%s)", err, string(out))
	}

	forbiddenSuffixes := []string{
		".db", ".sqlite", ".sqlite3", "-wal", "-shm", ".key", ".pem",
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		for _, suf := range forbiddenSuffixes {
			if strings.HasSuffix(lower, suf) {
				t.Fatalf("CRITICAL SECURITY VIOLATION (GATE-03 / S17): sensitive file visible in git status: %s", line)
			}
		}
		if strings.Contains(lower, "key-manifest") || (strings.Contains(lower, ".env") && !strings.HasSuffix(lower, ".env.example")) {
			t.Fatalf("CRITICAL SECURITY VIOLATION (GATE-03 / S17): key manifest or .env visible in git status: %s", line)
		}
	}
}
