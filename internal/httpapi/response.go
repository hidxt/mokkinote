package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
)

const (
	RefreshCookieName  = "mokki_refresh"
	RefreshCookiePath  = "/api/v1/auth"
	MaxJSONBodyBytes   = 1 << 20 // 1 MiB for M1 JSON auth/preferences endpoints
)

type metaEnvelope struct {
	RequestID  string `json:"requestId"`
	ServerTime string `json:"serverTime"`
}

type dataEnvelope struct {
	Data any          `json:"data"`
	Meta metaEnvelope `json:"meta"`
}

type errorObject struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Details   any    `json:"details,omitempty"`
	RequestID string `json:"requestId"`
}

type errorEnvelope struct {
	Error errorObject `json:"error"`
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(dataEnvelope{
		Data: data,
		Meta: metaEnvelope{
			RequestID:  RequestIDFromContext(r.Context()),
			ServerTime: time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorEnvelope{
		Error: errorObject{
			Code:      code,
			Message:   message,
			Details:   details,
			RequestID: RequestIDFromContext(r.Context()),
		},
	})
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}

	var rlErr *auth.RateLimitError
	if errors.As(err, &rlErr) {
		retryAfter := int(math.Ceil(time.Until(rlErr.LockedUntil).Seconds()))
		if retryAfter < 1 {
			retryAfter = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts; please try again later.", map[string]any{
			"retryAfterSeconds": retryAfter,
			"lockedUntil":       rlErr.LockedUntil.UTC().Format(time.RFC3339),
		})
		return
	}

	var tfErr *auth.TwoFactorChallengeError
	if errors.As(err, &tfErr) {
		writeError(w, r, http.StatusPreconditionRequired, "TWO_FACTOR_REQUIRED", "Two-factor authentication verification required.", map[string]any{
			"challengeToken": tfErr.ChallengeToken,
			"expiresAt":      tfErr.ExpiresAt.UTC().Format(time.RFC3339),
			"methods":        []string{"totp", "recovery_code"},
		})
		return
	}

	var revErr *auth.RevisionConflictError
	if errors.As(err, &revErr) {
		writeError(w, r, http.StatusConflict, "REVISION_CONFLICT", "Resource was modified by another session.", map[string]any{
			"entityType":       revErr.EntityType,
			"entityId":         revErr.EntityID,
			"expectedRevision": revErr.ExpectedRev,
			"serverRevision":   revErr.ServerRev,
			"serverUpdatedAt":  revErr.ServerUpdatedAt.UTC().Format(time.RFC3339Nano),
			"serverSnapshot":   revErr.ServerSnapshot,
		})
		return
	}

	switch {
	case errors.Is(err, auth.ErrBootstrapLocked):
		writeError(w, r, http.StatusGone, "BOOTSTRAP_LOCKED", "Instance is already initialized.", nil)
	case errors.Is(err, auth.ErrInvalidSetupToken):
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid or expired setup token.", nil)
	case errors.Is(err, auth.ErrInsecureTransport):
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials.", nil)
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Account is locked or archived.", nil)
	case errors.Is(err, auth.ErrInvalidTwoFactor):
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid two-factor authentication code.", nil)
	case errors.Is(err, auth.ErrInvalidToken), errors.Is(err, auth.ErrUnauthorized):
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required.", nil)
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions.", nil)
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "Resource not found.", nil)
	case errors.Is(err, auth.ErrRevisionConflict):
		writeError(w, r, http.StatusConflict, "REVISION_CONFLICT", "Resource revision conflict.", nil)
	case errors.Is(err, auth.ErrTwoFactorAlreadyOn), errors.Is(err, auth.ErrTwoFactorNotOn), errors.Is(err, auth.ErrTwoFactorNotSetup):
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error(), nil)
	case errors.Is(err, auth.ErrInvalidUsername), errors.Is(err, auth.ErrRecoveryConfirmFail),
		errors.Is(err, auth.ErrValidation), errors.Is(err, mrypto.ErrPasswordTooShort), errors.Is(err, mrypto.ErrPasswordTooLong):
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error(), nil)
	default:
		if strings.Contains(err.Error(), "timezone") {
			writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error(), nil)
			return
		}
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error.", nil)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if allowEmpty && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	// Reject trailing garbage after first JSON object.
	var extra any
	if err := dec.Decode(&extra); err != nil && !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func parseIfMatchRevision(header string) (int64, error) {
	h := strings.TrimSpace(header)
	if h == "" {
		return 0, nil
	}
	h = strings.TrimPrefix(h, "W/")
	h = strings.Trim(h, `"`)
	rev, err := strconv.ParseInt(h, 10, 64)
	if err != nil || rev < 1 {
		return 0, errors.New("invalid If-Match revision header")
	}
	return rev, nil
}

func setRefreshCookie(w http.ResponseWriter, token string, expiresAt time.Time, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    token,
		Path:     RefreshCookiePath,
		Expires:  expiresAt.UTC(),
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearRefreshCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     RefreshCookiePath,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}
