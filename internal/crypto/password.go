package crypto

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// Frozen Argon2id parameters per SECURITY.md §4.2 (S13).
	ArgonTime    uint32 = 3
	ArgonMemory  uint32 = 65536 // 64 MiB
	ArgonThreads uint8  = 4
	ArgonSaltLen        = 16
	ArgonKeyLen  uint32 = 32

	MinPasswordLength = 10
	MaxPasswordLength = 256
)

var (
	ErrPasswordTooShort = errors.New("password must be at least 10 characters")
	ErrPasswordTooLong  = errors.New("password exceeds maximum length")
	ErrInvalidHash      = errors.New("invalid argon2id password hash format")
)

// ValidatePasswordPolicy validates minimum password strength rules.
func ValidatePasswordPolicy(password string) error {
	if len([]rune(password)) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	if len(password) > MaxPasswordLength {
		return ErrPasswordTooLong
	}
	return nil
}

// HashPassword hashes a plaintext password with Argon2id and returns a standard PHC string.
func HashPassword(password string) (string, error) {
	if err := ValidatePasswordPolicy(password); err != nil {
		return "", err
	}
	salt := make([]byte, ArgonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, ArgonTime, ArgonMemory, ArgonThreads, ArgonKeyLen)
	defer clear(hash)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, ArgonMemory, ArgonTime, ArgonThreads, b64Salt, b64Hash), nil
}

// VerifyPassword verifies a plaintext password against a stored Argon2id PHC hash in constant time.
func VerifyPassword(password, encoded string) (bool, error) {
	if encoded == "" || encoded == "!" {
		return false, nil
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrInvalidHash
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrInvalidHash
	}

	var mem, iter uint32
	var threads uint8
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return false, ErrInvalidHash
	}
	for _, kv := range params {
		pair := strings.SplitN(kv, "=", 2)
		if len(pair) != 2 {
			return false, ErrInvalidHash
		}
		val, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return false, ErrInvalidHash
		}
		switch pair[0] {
		case "m":
			mem = uint32(val)
		case "t":
			iter = uint32(val)
		case "p":
			if val == 0 || val > 255 {
				return false, ErrInvalidHash
			}
			threads = uint8(val)
		default:
			return false, ErrInvalidHash
		}
	}
	if mem == 0 || iter == 0 || threads == 0 {
		return false, ErrInvalidHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false, ErrInvalidHash
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return false, ErrInvalidHash
	}

	actual := argon2.IDKey([]byte(password), salt, iter, mem, threads, uint32(len(expected)))
	defer clear(actual)

	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
