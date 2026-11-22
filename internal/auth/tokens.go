package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	JWTIssuer          = "mokkinote"
	AccessTokenTTL     = 15 * time.Minute
	RefreshTokenTTL    = 30 * 24 * time.Hour
	ChallengeTokenTTL  = 5 * time.Minute
	MediaTicketTTL     = 15 * time.Minute // B3: long audio/video Range playback with auto-renew
	SetupTokenTTL      = 24 * time.Hour
	RefreshCookieName  = "mokki_refresh"
	RefreshCookiePath  = "/api/v1/auth"
	PATPrefix          = "mk_pat_"
	RefreshTokenPrefix = "mk_rt_"
	SetupTokenPrefix   = "mkn_setup_"
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")
)

type AccessClaims struct {
	Type         string `json:"typ"`
	Role         string `json:"role"`
	TokenVersion int64  `json:"tv"`
	SessionID    string `json:"sid"`
	jwt.RegisteredClaims
}

type ChallengeClaims struct {
	Type        string `json:"typ"`
	Fingerprint string `json:"fp"`
	jwt.RegisteredClaims
}

type MediaTicketClaims struct {
	Type         string `json:"typ"`
	SessionID    string `json:"sid"`
	AttachmentID string `json:"aid"`
	TokenVersion int64  `json:"tv"`
	jwt.RegisteredClaims
}

func GenerateAccessToken(signingKey []byte, userID, role, sessionID string, tokenVersion int64, now time.Time) (string, time.Time, error) {
	exp := now.Add(AccessTokenTTL)
	claims := AccessClaims{
		Type:         "access",
		Role:         role,
		TokenVersion: tokenVersion,
		SessionID:    sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    JWTIssuer,
			Subject:   userID,
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(signingKey)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, exp, nil
}

func ParseAccessToken(signingKey []byte, tokenStr string, now time.Time) (*AccessClaims, error) {
	claims := &AccessClaims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
		return signingKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(JWTIssuer),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil || claims.Type != "access" || claims.Subject == "" || claims.SessionID == "" {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

func GenerateChallengeToken(signingKey []byte, userID, fingerprint string, now time.Time) (string, time.Time, string, error) {
	exp := now.Add(ChallengeTokenTTL)
	jti := uuid.NewString()
	claims := ChallengeClaims{
		Type:        "2fa_challenge",
		Fingerprint: fingerprint,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    JWTIssuer,
			Subject:   userID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(signingKey)
	if err != nil {
		return "", time.Time{}, "", err
	}
	return signed, exp, jti, nil
}

func ParseChallengeToken(signingKey []byte, tokenStr string, now time.Time) (*ChallengeClaims, error) {
	claims := &ChallengeClaims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
		return signingKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(JWTIssuer),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil || claims.Type != "2fa_challenge" || claims.Subject == "" || claims.ID == "" {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

func GenerateMediaTicket(mediaKey []byte, userID, sessionID, attachmentID string, tokenVersion int64, now time.Time) (string, time.Time, error) {
	exp := now.Add(MediaTicketTTL)
	claims := MediaTicketClaims{
		Type:         "media_read",
		SessionID:    sessionID,
		AttachmentID: attachmentID,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    JWTIssuer,
			Subject:   userID,
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(mediaKey)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, exp, nil
}

func ParseMediaTicket(mediaKey []byte, tokenStr string, now time.Time) (*MediaTicketClaims, error) {
	claims := &MediaTicketClaims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
		return mediaKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(JWTIssuer),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil || claims.Type != "media_read" || claims.Subject == "" || claims.AttachmentID == "" || claims.SessionID == "" {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

func GenerateOpaqueToken(prefix string, randomBytes int) (string, error) {
	buf := make([]byte, randomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("rand read: %w", err)
	}
	return prefix + hex.EncodeToString(buf), nil
}

func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func NewUUIDv7() string {
	u, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return u.String()
}
