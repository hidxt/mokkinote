package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/hkdf"
)

const (
	ManifestVersion     = 1
	recoveryKeyPrefix   = "MKN1"
	recoveryWrapInfo    = "mokkinote:recovery-wrap:v1"
	manifestAADPrefix   = "mokkinote:key-manifest:v1|"
	totpSubkeyInfo      = "mokkinote:totp-v1"
	jwtSubkeyInfo       = "mokkinote:jwt-signing-v1"
	mediaTicketKeyInfo  = "mokkinote:media-ticket-v1"
)

var (
	ErrMasterKeyMissing     = errors.New("master key is not configured")
	ErrMasterKeyInvalid     = errors.New("master key must decode to 32 bytes (64 hex chars or base64)")
	ErrMasterKeyCoLocated   = errors.New("master key file must not be located inside the database data directory (S1)")
	ErrMasterKeyPermissions = errors.New("master key file permissions are too broad; require 0600 (S1)")
	ErrManifestInvalid      = errors.New("key manifest is invalid or corrupted")
	ErrKeyUnwrapFailed      = errors.New("failed to authenticate/unwrap key material")
	ErrRecoveryKeyInvalid   = errors.New("invalid recovery key")
)

// WrappedKey holds an AES-256-GCM wrapped 32-byte key.
type WrappedKey struct {
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

// KeyManifest stores dual-wrapped DEK_db and KEK_attach outside the SQLCipher database.
type KeyManifest struct {
	Version                  int        `json:"version"`
	KeyID                    string     `json:"keyId"`
	ActiveAttachKeyVer       uint32     `json:"activeAttachKeyVer"`
	WrappedDekDB             WrappedKey `json:"wrappedDekDb"`
	WrappedKekAttach         WrappedKey `json:"wrappedKekAttach"`
	RecoveryWrappedDekDB     WrappedKey `json:"recoveryWrappedDekDb"`
	RecoveryWrappedKekAttach WrappedKey `json:"recoveryWrappedKekAttach"`
	RecoveryKeyFingerprint   string     `json:"recoveryKeyFingerprint"`
	CreatedAtMs              int64      `json:"createdAtMs"`
	UpdatedAtMs              int64      `json:"updatedAtMs"`
}

// UnlockedKeys holds in-memory plaintext key material derived/unwrapped at startup.
type UnlockedKeys struct {
	KeyID              string
	ActiveAttachKeyVer uint32
	DEKDB              [32]byte
	KEKAttach          [32]byte
	TOTPKey            [32]byte
	JWTSigningKey      [32]byte
	MediaTicketKey     [32]byte
}

// Zero clears sensitive key bytes from memory.
func (u *UnlockedKeys) Zero() {
	clear(u.DEKDB[:])
	clear(u.KEKAttach[:])
	clear(u.TOTPKey[:])
	clear(u.JWTSigningKey[:])
	clear(u.MediaTicketKey[:])
}

// DEKDBHex returns the 64-char hex representation for SQLCipher PRAGMA key = "x'<hex>'".
func (u *UnlockedKeys) DEKDBHex() string {
	return hex.EncodeToString(u.DEKDB[:])
}

// LoadMasterKey loads the 32-byte KEK_master from either keyFile or envVal,
// enforcing S1 physical separation from dataDir and file permission checks.
func LoadMasterKey(keyFile, envVal, dataDir string) ([32]byte, error) {
	var zero [32]byte
	keyFile = strings.TrimSpace(keyFile)
	envVal = strings.TrimSpace(envVal)

	if keyFile != "" {
		absKey, err := filepath.Abs(keyFile)
		if err != nil {
			return zero, fmt.Errorf("resolve master key file: %w", err)
		}
		if dataDir != "" {
			absData, err := filepath.Abs(dataDir)
			if err == nil && isSubPath(absData, absKey) {
				return zero, ErrMasterKeyCoLocated
			}
		}
		info, err := os.Stat(absKey)
		if err != nil {
			return zero, fmt.Errorf("stat master key file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return zero, ErrMasterKeyInvalid
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return zero, ErrMasterKeyPermissions
		}
		raw, err := os.ReadFile(absKey)
		if err != nil {
			return zero, fmt.Errorf("read master key file: %w", err)
		}
		defer clear(raw)
		return DecodeKey32(string(raw))
	}

	if envVal != "" {
		return DecodeKey32(envVal)
	}

	return zero, ErrMasterKeyMissing
}

// DecodeKey32 parses a 32-byte key encoded as 64-char hex or base64 (standard/raw).
func DecodeKey32(encoded string) ([32]byte, error) {
	var out [32]byte
	s := strings.TrimSpace(encoded)
	if len(s) == 64 {
		b, err := hex.DecodeString(s)
		if err == nil && len(b) == 32 {
			copy(out[:], b)
			clear(b)
			return out, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err == nil && len(b) == 32 {
			copy(out[:], b)
			clear(b)
			return out, nil
		}
	}
	return out, ErrMasterKeyInvalid
}

// GenerateRandomKey32 generates 32 cryptographically random bytes.
func GenerateRandomKey32() ([32]byte, error) {
	var k [32]byte
	if _, err := rand.Read(k[:]); err != nil {
		return k, fmt.Errorf("rand read: %w", err)
	}
	return k, nil
}

// GenerateRecoveryKey creates a 256-bit recovery key formatted as grouped Base32 (MKN1-XXXX-...).
func GenerateRecoveryKey() (string, error) {
	raw, err := GenerateRandomKey32()
	if err != nil {
		return "", err
	}
	defer clear(raw[:])

	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])
	// 32 bytes -> 52 base32 chars -> 13 groups of 4 chars prefixed by MKN1.
	groups := make([]string, 0, 14)
	groups = append(groups, recoveryKeyPrefix)
	for i := 0; i < len(encoded); i += 4 {
		end := i + 4
		if end > len(encoded) {
			end = len(encoded)
		}
		groups = append(groups, encoded[i:end])
	}
	return strings.Join(groups, "-"), nil
}

// NormalizeRecoveryKey canonicalizes a user-entered recovery key and validates its 256-bit payload.
func NormalizeRecoveryKey(input string) (string, [32]byte, error) {
	var zero [32]byte
	clean := strings.ToUpper(strings.TrimSpace(input))
	clean = strings.ReplaceAll(clean, "-", "")
	clean = strings.ReplaceAll(clean, " ", "")
	if !strings.HasPrefix(clean, recoveryKeyPrefix) {
		return "", zero, ErrRecoveryKeyInvalid
	}
	body := strings.TrimPrefix(clean, recoveryKeyPrefix)
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(body)
	if err != nil || len(decoded) != 32 {
		return "", zero, ErrRecoveryKeyInvalid
	}
	var raw [32]byte
	copy(raw[:], decoded)
	clear(decoded)
	return recoveryKeyPrefix + "-" + body, raw, nil
}

// RecoveryKeyFingerprint computes the deterministic SHA-256 fingerprint of a normalized recovery key.
func RecoveryKeyFingerprint(input string) (string, error) {
	canonical, raw, err := NormalizeRecoveryKey(input)
	if err != nil {
		return "", err
	}
	clear(raw[:])
	sum := sha256.Sum256([]byte(canonical))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// VerifyRecoveryKeyFingerprint checks user input against a stored sha256 fingerprint in constant time.
func VerifyRecoveryKeyFingerprint(input, storedFingerprint string) bool {
	fp, err := RecoveryKeyFingerprint(input)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(fp), []byte(storedFingerprint)) == 1
}

// DeriveSubkey derives a 32-byte purpose-separated key using HKDF-SHA256.
func DeriveSubkey(ikm, salt []byte, info string) ([32]byte, error) {
	var out [32]byte
	r := hkdf.New(sha256.New, ikm, salt, []byte(info))
	if _, err := io.ReadFull(r, out[:]); err != nil {
		return out, fmt.Errorf("hkdf derive: %w", err)
	}
	return out, nil
}

// BootstrapManifest creates a brand-new key-manifest.json with fresh DEK_db, KEK_attach, and RecoveryKey.
func BootstrapManifest(manifestPath string, kekMaster [32]byte) (*KeyManifest, UnlockedKeys, string, error) {
	var empty UnlockedKeys
	dekDB, err := GenerateRandomKey32()
	if err != nil {
		return nil, empty, "", err
	}
	kekAttach, err := GenerateRandomKey32()
	if err != nil {
		clear(dekDB[:])
		return nil, empty, "", err
	}
	recoveryPlain, err := GenerateRecoveryKey()
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, "", err
	}
	manifest, err := buildManifest(kekMaster, dekDB, kekAttach, recoveryPlain, 1)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, "", err
	}
	if err := WriteManifestAtomic(manifestPath, manifest); err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, "", err
	}
	unlocked, err := buildUnlockedKeys(manifest, kekMaster, dekDB, kekAttach)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, "", err
	}
	return manifest, unlocked, recoveryPlain, nil
}

// OpenManifest reads manifestPath and unwraps DEK_db and KEK_attach using kekMaster.
func OpenManifest(manifestPath string, kekMaster [32]byte) (*KeyManifest, UnlockedKeys, error) {
	var empty UnlockedKeys
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		return nil, empty, err
	}
	dekDB, err := unwrapKey32(kekMaster, manifestAAD(manifest.KeyID, "dek_db"), manifest.WrappedDekDB)
	if err != nil {
		return nil, empty, err
	}
	kekAttach, err := unwrapKey32(kekMaster, manifestAAD(manifest.KeyID, "kek_attach"), manifest.WrappedKekAttach)
	if err != nil {
		clear(dekDB[:])
		return nil, empty, err
	}
	unlocked, err := buildUnlockedKeys(manifest, kekMaster, dekDB, kekAttach)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, err
	}
	return manifest, unlocked, nil
}

// RecoverManifest unwraps DEK_db and KEK_attach via RecoveryKey and re-wraps them under newKekMaster.
func RecoverManifest(manifestPath, recoveryKey string, newKekMaster [32]byte) (*KeyManifest, UnlockedKeys, error) {
	var empty UnlockedKeys
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		return nil, empty, err
	}
	if !VerifyRecoveryKeyFingerprint(recoveryKey, manifest.RecoveryKeyFingerprint) {
		return nil, empty, ErrRecoveryKeyInvalid
	}
	recWrapKey, err := deriveRecoveryWrapKey(recoveryKey)
	if err != nil {
		return nil, empty, err
	}
	defer clear(recWrapKey[:])

	dekDB, err := unwrapKey32(recWrapKey, manifestAAD(manifest.KeyID, "recovery_dek_db"), manifest.RecoveryWrappedDekDB)
	if err != nil {
		return nil, empty, err
	}
	kekAttach, err := unwrapKey32(recWrapKey, manifestAAD(manifest.KeyID, "recovery_kek_attach"), manifest.RecoveryWrappedKekAttach)
	if err != nil {
		clear(dekDB[:])
		return nil, empty, err
	}

	wDek, err := wrapKey32(newKekMaster, manifestAAD(manifest.KeyID, "dek_db"), dekDB)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, err
	}
	wAttach, err := wrapKey32(newKekMaster, manifestAAD(manifest.KeyID, "kek_attach"), kekAttach)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, err
	}

	updated := *manifest
	updated.WrappedDekDB = wDek
	updated.WrappedKekAttach = wAttach
	updated.UpdatedAtMs = time.Now().UTC().UnixMilli()
	if err := WriteManifestAtomic(manifestPath, &updated); err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, err
	}
	unlocked, err := buildUnlockedKeys(&updated, newKekMaster, dekDB, kekAttach)
	if err != nil {
		clear(dekDB[:])
		clear(kekAttach[:])
		return nil, empty, err
	}
	return &updated, unlocked, nil
}

// RewrapKEK re-wraps existing DEK_db and KEK_attach from oldKek to newKek without touching DB pages.
func RewrapKEK(manifestPath string, oldKek, newKek [32]byte) (*KeyManifest, error) {
	manifest, unlocked, err := OpenManifest(manifestPath, oldKek)
	if err != nil {
		return nil, err
	}
	defer unlocked.Zero()

	wDek, err := wrapKey32(newKek, manifestAAD(manifest.KeyID, "dek_db"), unlocked.DEKDB)
	if err != nil {
		return nil, err
	}
	wAttach, err := wrapKey32(newKek, manifestAAD(manifest.KeyID, "kek_attach"), unlocked.KEKAttach)
	if err != nil {
		return nil, err
	}
	updated := *manifest
	updated.WrappedDekDB = wDek
	updated.WrappedKekAttach = wAttach
	updated.UpdatedAtMs = time.Now().UTC().UnixMilli()
	if err := WriteManifestAtomic(manifestPath, &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

// BuildRekeyedManifest constructs a new manifest for a newly rotated DEK_db per B1:
// if preserveRecoveryKey is non-empty, validates it against the old manifest fingerprint and re-wraps;
// otherwise generates a brand-new 256-bit RecoveryKey.
func BuildRekeyedManifest(oldManifest *KeyManifest, kekMaster, newDekDB, kekAttach [32]byte, preserveRecoveryKey string) (*KeyManifest, string, error) {
	recoveryKey := ""
	if strings.TrimSpace(preserveRecoveryKey) != "" {
		if !VerifyRecoveryKeyFingerprint(preserveRecoveryKey, oldManifest.RecoveryKeyFingerprint) {
			return nil, "", ErrRecoveryKeyInvalid
		}
		recoveryKey = preserveRecoveryKey
	} else {
		var err error
		recoveryKey, err = GenerateRecoveryKey()
		if err != nil {
			return nil, "", err
		}
	}
	m, err := buildManifest(kekMaster, newDekDB, kekAttach, recoveryKey, oldManifest.ActiveAttachKeyVer)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(preserveRecoveryKey) != "" {
		return m, "", nil
	}
	return m, recoveryKey, nil
}

// ReadManifest loads and validates key-manifest.json from disk.
func ReadManifest(manifestPath string) (*KeyManifest, error) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var m KeyManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrManifestInvalid, err)
	}
	if m.Version != ManifestVersion || m.KeyID == "" || m.RecoveryKeyFingerprint == "" ||
		len(m.WrappedDekDB.Ciphertext) == 0 || len(m.RecoveryWrappedDekDB.Ciphertext) == 0 {
		return nil, ErrManifestInvalid
	}
	return &m, nil
}

// WriteManifestAtomic writes key-manifest.json with 0600 permissions via temp file + fsync + rename.
func WriteManifestAtomic(manifestPath string, m *KeyManifest) error {
	dir := filepath.Dir(manifestPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mkdir manifest dir: %w", err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	tmpPath := manifestPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open temp manifest: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp manifest: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp manifest: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp manifest: %w", err)
	}
	if err := os.Rename(tmpPath, manifestPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename manifest: %w", err)
	}
	return nil
}

func buildManifest(kekMaster, dekDB, kekAttach [32]byte, recoveryKey string, attachKeyVer uint32) (*KeyManifest, error) {
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	keyID := hex.EncodeToString(idBytes)
	fp, err := RecoveryKeyFingerprint(recoveryKey)
	if err != nil {
		return nil, err
	}
	recWrapKey, err := deriveRecoveryWrapKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	defer clear(recWrapKey[:])

	wDek, err := wrapKey32(kekMaster, manifestAAD(keyID, "dek_db"), dekDB)
	if err != nil {
		return nil, err
	}
	wAttach, err := wrapKey32(kekMaster, manifestAAD(keyID, "kek_attach"), kekAttach)
	if err != nil {
		return nil, err
	}
	rwDek, err := wrapKey32(recWrapKey, manifestAAD(keyID, "recovery_dek_db"), dekDB)
	if err != nil {
		return nil, err
	}
	rwAttach, err := wrapKey32(recWrapKey, manifestAAD(keyID, "recovery_kek_attach"), kekAttach)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().UnixMilli()
	return &KeyManifest{
		Version:                  ManifestVersion,
		KeyID:                    keyID,
		ActiveAttachKeyVer:       attachKeyVer,
		WrappedDekDB:             wDek,
		WrappedKekAttach:         wAttach,
		RecoveryWrappedDekDB:     rwDek,
		RecoveryWrappedKekAttach: rwAttach,
		RecoveryKeyFingerprint:   fp,
		CreatedAtMs:              now,
		UpdatedAtMs:              now,
	}, nil
}

func buildUnlockedKeys(m *KeyManifest, _ [32]byte, dekDB, kekAttach [32]byte) (UnlockedKeys, error) {
	// Derive TOTPKey from kekAttach (dual-wrapped in key-manifest.json) so rewrap-kek,
	// recover, and rekey-db never break existing encrypted user_totp secrets.
	totpKey, err := DeriveSubkey(kekAttach[:], nil, totpSubkeyInfo)
	if err != nil {
		return UnlockedKeys{}, err
	}
	// Derive JWT and MediaTicket signing keys from dekDB + KeyID so rewrap-kek/recover keep
	// continuity while rekey-db automatically rotates signing keys.
	jwtKey, err := DeriveSubkey(dekDB[:], []byte(m.KeyID), jwtSubkeyInfo)
	if err != nil {
		return UnlockedKeys{}, err
	}
	mediaKey, err := DeriveSubkey(dekDB[:], []byte(m.KeyID), mediaTicketKeyInfo)
	if err != nil {
		return UnlockedKeys{}, err
	}
	return UnlockedKeys{
		KeyID:              m.KeyID,
		ActiveAttachKeyVer: m.ActiveAttachKeyVer,
		DEKDB:              dekDB,
		KEKAttach:          kekAttach,
		TOTPKey:            totpKey,
		JWTSigningKey:      jwtKey,
		MediaTicketKey:     mediaKey,
	}, nil
}

func deriveRecoveryWrapKey(recoveryKey string) ([32]byte, error) {
	_, raw, err := NormalizeRecoveryKey(recoveryKey)
	if err != nil {
		return [32]byte{}, err
	}
	defer clear(raw[:])
	return DeriveSubkey(raw[:], nil, recoveryWrapInfo)
}

func manifestAAD(keyID, purpose string) []byte {
	return []byte(manifestAADPrefix + keyID + "|" + purpose)
}

func wrapKey32(kek [32]byte, aad []byte, plain [32]byte) (WrappedKey, error) {
	nonce, ct, err := SealAESGCM(kek, aad, plain[:])
	if err != nil {
		return WrappedKey{}, err
	}
	return WrappedKey{Nonce: nonce, Ciphertext: ct}, nil
}

func unwrapKey32(kek [32]byte, aad []byte, w WrappedKey) ([32]byte, error) {
	var out [32]byte
	plain, err := OpenAESGCM(kek, aad, w.Nonce, w.Ciphertext)
	if err != nil {
		return out, ErrKeyUnwrapFailed
	}
	defer clear(plain)
	if len(plain) != 32 {
		return out, ErrKeyUnwrapFailed
	}
	copy(out[:], plain)
	return out, nil
}

// SealAESGCM encrypts plaintext with AES-256-GCM and a fresh 12-byte random nonce.
func SealAESGCM(key [32]byte, aad, plaintext []byte) (nonce, ciphertext []byte, err error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = gcm.Seal(nil, nonce, plaintext, aad)
	return nonce, ciphertext, nil
}

// OpenAESGCM authenticates and decrypts AES-256-GCM ciphertext.
func OpenAESGCM(key [32]byte, aad, nonce, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() || len(ciphertext) < gcm.Overhead() {
		return nil, ErrKeyUnwrapFailed
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrKeyUnwrapFailed
	}
	return plain, nil
}

func isSubPath(parent, target string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	rel = filepath.Clean(rel)
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}
