package ai

import (
	"strconv"
	"strings"
	"unicode/utf8"

	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

const providerKeyInfo = "mokkinote:ai-provider-key:v1"

func providerKeyAAD(id string, version int) []byte {
	return []byte("mokkinote:ai-provider:v1|" + id + "|" + strconv.Itoa(version))
}

func sealAPIKey(kek [32]byte, id string, version int, plaintext []byte) ([]byte, []byte, error) {
	key, err := mrypto.DeriveSubkey(kek[:], nil, providerKeyInfo)
	if err != nil {
		return nil, nil, err
	}
	defer clear(key[:])
	return mrypto.SealAESGCM(key, providerKeyAAD(id, version), plaintext)
}

func openAPIKey(kek [32]byte, id string, version int, nonce, ciphertext []byte) ([]byte, error) {
	key, err := mrypto.DeriveSubkey(kek[:], nil, providerKeyInfo)
	if err != nil {
		return nil, err
	}
	defer clear(key[:])
	return mrypto.OpenAESGCM(key, providerKeyAAD(id, version), nonce, ciphertext)
}

// MaskAPIKey exposes at most four trailing characters and the conventional sk- prefix.
func MaskAPIKey(raw string) string {
	if !utf8.ValidString(raw) || utf8.RuneCountInString(raw) < 12 {
		return "***"
	}
	i := len(raw)
	for range 4 {
		_, width := utf8.DecodeLastRuneInString(raw[:i])
		i -= width
	}
	prefix := ""
	if strings.HasPrefix(raw, "sk-") {
		prefix = "sk-"
	}
	return prefix + "..." + raw[i:]
}
