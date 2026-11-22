package crypto

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPasswordArgon2idAndPolicy(t *testing.T) {
	if err := ValidatePasswordPolicy("short123"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("expected ErrPasswordTooShort, got %v", err)
	}
	if err := ValidatePasswordPolicy(strings.Repeat("a", MaxPasswordLength+1)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("expected ErrPasswordTooLong, got %v", err)
	}
	if err := ValidatePasswordPolicy("MokkiNote#2026Strong!"); err != nil {
		t.Fatalf("expected strong password valid, got %v", err)
	}

	hash, err := HashPassword("MokkiNote#2026Strong!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	ok, err := VerifyPassword("MokkiNote#2026Strong!", hash)
	if err != nil || !ok {
		t.Fatalf("expected VerifyPassword true, got ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword("WrongPassword#2026!", hash)
	if err != nil || ok {
		t.Fatalf("expected VerifyPassword false for wrong password, got ok=%v err=%v", ok, err)
	}
}

func TestMasterKeyPhysicalSeparation_S1(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	keysDir := filepath.Join(tmp, "keys")
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(keysDir, 0o700)

	rawKey, _ := GenerateRandomKey32()
	keyHex := hex.EncodeToString(rawKey[:])

	// S1 violation: keyfile inside dataDir MUST be rejected.
	badKeyFile := filepath.Join(dataDir, "master.key")
	if err := os.WriteFile(badKeyFile, []byte(keyHex), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMasterKey(badKeyFile, "", dataDir); !errors.Is(err, ErrMasterKeyCoLocated) {
		t.Fatalf("expected ErrMasterKeyCoLocated, got %v", err)
	}

	// Valid separated keyfile outside dataDir succeeds.
	goodKeyFile := filepath.Join(keysDir, "master.key")
	if err := os.WriteFile(goodKeyFile, []byte(keyHex), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadMasterKey(goodKeyFile, "", dataDir)
	if err != nil {
		t.Fatalf("LoadMasterKey valid: %v", err)
	}
	if loaded != rawKey {
		t.Fatal("loaded key mismatch")
	}
}

func TestEnvelopeBootstrapRewrapRecover(t *testing.T) {
	tmp := t.TempDir()
	manifestPath := filepath.Join(tmp, "key-manifest.json")
	kek1, _ := GenerateRandomKey32()
	kek2, _ := GenerateRandomKey32()
	kek3, _ := GenerateRandomKey32()

	m, keys1, recKey, err := BootstrapManifest(manifestPath, kek1)
	if err != nil {
		t.Fatalf("BootstrapManifest: %v", err)
	}
	if !VerifyRecoveryKeyFingerprint(recKey, m.RecoveryKeyFingerprint) {
		t.Fatal("recovery key fingerprint mismatch")
	}

	// Wrong KEK must fail closed.
	if _, _, err := OpenManifest(manifestPath, kek2); !errors.Is(err, ErrKeyUnwrapFailed) {
		t.Fatalf("expected ErrKeyUnwrapFailed with wrong KEK, got %v", err)
	}

	// RewrapKEK from kek1 -> kek2 preserves DEKDB, KEKAttach, and TOTPKey.
	if _, err := RewrapKEK(manifestPath, kek1, kek2); err != nil {
		t.Fatalf("RewrapKEK: %v", err)
	}
	_, keys2, err := OpenManifest(manifestPath, kek2)
	if err != nil {
		t.Fatalf("OpenManifest after rewrap: %v", err)
	}
	if keys2.DEKDB != keys1.DEKDB || keys2.KEKAttach != keys1.KEKAttach || keys2.TOTPKey != keys1.TOTPKey {
		t.Fatal("RewrapKEK altered DEKDB/KEKAttach/TOTPKey")
	}

	// RecoverManifest using RecoveryKey onto kek3 preserves DEKDB, KEKAttach, and TOTPKey.
	_, keys3, err := RecoverManifest(manifestPath, recKey, kek3)
	if err != nil {
		t.Fatalf("RecoverManifest: %v", err)
	}
	if keys3.DEKDB != keys1.DEKDB || keys3.KEKAttach != keys1.KEKAttach || keys3.TOTPKey != keys1.TOTPKey {
		t.Fatal("RecoverManifest altered DEKDB/KEKAttach/TOTPKey")
	}
}

func TestChunkedAEAD_EncryptRangeAndTamperDefense(t *testing.T) {
	kekAttach, _ := GenerateRandomKey32()
	meta0, err := NewChunkMeta("att-00", "user-01", 1)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Zero-byte payload edge case.
	var zeroBuf bytes.Buffer
	plainSz0, encSz0, sha0, err := EncryptStream(&zeroBuf, bytes.NewReader(nil), meta0, kekAttach)
	if err != nil {
		t.Fatalf("EncryptStream 0-byte: %v", err)
	}
	if plainSz0 != 0 || encSz0 != ExpectedEncryptedSize(0, DefaultChunkSize) {
		t.Fatalf("unexpected 0-byte sizes: plain=%d enc=%d", plainSz0, encSz0)
	}
	var out0 bytes.Buffer
	decSha0, err := DecryptStream(&out0, bytes.NewReader(zeroBuf.Bytes()), meta0, 0, kekAttach)
	if err != nil || out0.Len() != 0 || decSha0 != sha0 {
		t.Fatalf("DecryptStream 0-byte: len=%d sha=%q err=%v", out0.Len(), decSha0, err)
	}

	// 2. Multi-chunk payload (~170 KiB = 3 chunks of 64 KiB + tail).
	meta, err := NewChunkMeta("att-01", "user-01", 1)
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, 2*int(DefaultChunkSize)+37123)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var encBuf bytes.Buffer
	plainSz, encSz, plainSHA, err := EncryptStream(&encBuf, bytes.NewReader(plain), meta, kekAttach)
	if err != nil {
		t.Fatalf("EncryptStream: %v", err)
	}
	if plainSz != int64(len(plain)) || encSz != ExpectedEncryptedSize(plainSz, DefaultChunkSize) {
		t.Fatalf("unexpected sizes: plain=%d enc=%d", plainSz, encSz)
	}
	encBytes := encBuf.Bytes()

	// Full decrypt matches byte-for-byte & SHA-256.
	var decBuf bytes.Buffer
	decSHA, err := DecryptStream(&decBuf, bytes.NewReader(encBytes), meta, plainSz, kekAttach)
	if err != nil {
		t.Fatalf("DecryptStream: %v", err)
	}
	if decSHA != plainSHA || !bytes.Equal(decBuf.Bytes(), plain) {
		t.Fatal("decrypted bytes or SHA-256 differ from plaintext")
	}

	// HTTP 206 Range seek across chunk boundary (65530..65599 inclusive).
	var rangeBuf bytes.Buffer
	if err := DecryptRange(&rangeBuf, bytes.NewReader(encBytes), meta, plainSz, 65530, 65599, kekAttach); err != nil {
		t.Fatalf("DecryptRange: %v", err)
	}
	if !bytes.Equal(rangeBuf.Bytes(), plain[65530:65600]) {
		t.Fatal("range read across chunk boundary mismatch")
	}

	// 3. Cross-attachment swap (AAD defense) MUST fail.
	badAttMeta := meta
	badAttMeta.AttachmentID = "att-99"
	if _, err := DecryptStream(nil, bytes.NewReader(encBytes), badAttMeta, plainSz, kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on attachmentID swap, got %v", err)
	}

	// 4. Cross-owner swap (AAD defense) MUST fail.
	badOwnerMeta := meta
	badOwnerMeta.OwnerID = "user-99"
	if _, err := DecryptStream(nil, bytes.NewReader(encBytes), badOwnerMeta, plainSz, kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on ownerID swap, got %v", err)
	}

	// 5. Single-bit ciphertext tamper MUST fail.
	tampered := append([]byte(nil), encBytes...)
	tampered[ChunkHeaderSize+20] ^= 0x01
	if _, err := DecryptStream(nil, bytes.NewReader(tampered), meta, plainSz, kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on tampered byte, got %v", err)
	}

	// 6. Chunk reorder (swap chunk 0 and chunk 1) MUST fail via chunkIndex AAD.
	reordered := append([]byte(nil), encBytes...)
	chunkFrameLen := int(DefaultChunkSize) + GCMTagSize
	c0Start := ChunkHeaderSize
	c1Start := c0Start + chunkFrameLen
	c0 := append([]byte(nil), reordered[c0Start:c1Start]...)
	c1 := append([]byte(nil), reordered[c1Start:c1Start+chunkFrameLen]...)
	copy(reordered[c0Start:c1Start], c1)
	copy(reordered[c1Start:c1Start+chunkFrameLen], c0)
	if _, err := DecryptStream(nil, bytes.NewReader(reordered), meta, plainSz, kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on reordered chunks, got %v", err)
	}

	// 7. Tail truncation (drop final chunk) MUST fail via isFinal AAD / length check.
	truncated := encBytes[:c1Start+chunkFrameLen]
	if _, err := DecryptStream(nil, bytes.NewReader(truncated), meta, plainSz, kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on truncated ciphertext (original plainSize), got %v", err)
	}
	// Even if attacker claims plainSize = 2*DefaultChunkSize, chunk 1 has isFinal=0 so AAD MUST reject!
	if _, err := DecryptStream(nil, bytes.NewReader(truncated), meta, int64(2*DefaultChunkSize), kekAttach); !errors.Is(err, ErrChunkAuthFailed) {
		t.Fatalf("expected ErrChunkAuthFailed on truncated ciphertext with forged plainSize (isFinal AAD), got %v", err)
	}
}
