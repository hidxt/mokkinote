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

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

const (
	RefreshCookieName = "mokki_refresh"
	RefreshCookiePath = "/api/v1/auth"
	MaxJSONBodyBytes  = 4 << 20 // 4 MiB ceiling for JSON payloads (mindmap tree cap is 2 MiB)
)

type metaEnvelope struct {
	RequestID  string  `json:"requestId"`
	ServerTime string  `json:"serverTime"`
	NextCursor *string `json:"nextCursor,omitempty"`
	HasMore    *bool   `json:"hasMore,omitempty"`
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

func writeListJSON(w http.ResponseWriter, r *http.Request, items any, hasMore bool, nextCursor *string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	hm := hasMore
	_ = json.NewEncoder(w).Encode(dataEnvelope{
		Data: map[string]any{"items": items},
		Meta: metaEnvelope{
			RequestID:  RequestIDFromContext(r.Context()),
			ServerTime: time.Now().UTC().Format(time.RFC3339Nano),
			NextCursor: nextCursor,
			HasMore:    &hm,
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
	case errors.Is(err, msync.ErrSyncCursorExpired):
		writeError(w, r, http.StatusGone, "SYNC_CURSOR_EXPIRED", err.Error(), nil)
	case errors.Is(err, attachments.ErrOperationInProgress), errors.Is(err, migration.ErrOperationInProgress):
		writeError(w, r, http.StatusConflict, "OPERATION_IN_PROGRESS", err.Error(), nil)
	case errors.Is(err, migration.ErrWALAcknowledgement), errors.Is(err, migration.ErrInvalidState):
		writeError(w, r, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error(), nil)
	case errors.Is(err, migration.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
	case errors.Is(err, migration.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error(), nil)
	case errors.Is(err, migration.ErrInvalidRequest), errors.Is(err, migration.ErrChunkChecksum), errors.Is(err, migration.ErrIncompleteUpload), errors.Is(err, migration.ErrSourceChanged):
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
	case errors.Is(err, migration.ErrInvalidSQLiteFile), errors.Is(err, migration.ErrCorruptSQLite), errors.Is(err, migration.ErrUnsupportedSchema), errors.Is(err, migration.ErrUnsafePath):
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error(), nil)
	case errors.Is(err, ai.ErrSSRFBlocked):
		writeError(w, r, http.StatusBadRequest, "SSRF_BLOCKED", err.Error(), nil)
	case errors.Is(err, ai.ErrAINotConfigured):
		writeError(w, r, http.StatusServiceUnavailable, "AI_NOT_CONFIGURED", err.Error(), nil)
	case errors.Is(err, ai.ErrSTTNotConfigured):
		writeError(w, r, http.StatusServiceUnavailable, "STT_NOT_CONFIGURED", err.Error(), nil)
	case errors.Is(err, ai.ErrAIUpstream):
		writeError(w, r, http.StatusBadGateway, "AI_UPSTREAM_ERROR", err.Error(), nil)
	case errors.Is(err, attachments.ErrStorageMigrating):
		writeError(w, r, http.StatusServiceUnavailable, "STORAGE_MIGRATING", err.Error(), nil)
	case errors.Is(err, msync.ErrIdempotencyConflict), errors.Is(err, auth.ErrAlreadyExists):
		writeError(w, r, http.StatusConflict, "ALREADY_EXISTS", err.Error(), nil)
	case errors.Is(err, notes.ErrPayloadTooLarge), errors.Is(err, attachments.ErrPayloadTooLarge), errors.Is(err, mindmaps.ErrPayloadTooLarge):
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", err.Error(), nil)
	case errors.Is(err, mindmaps.ErrInvalidTree), errors.Is(err, attachments.ErrChecksumMismatch):
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
	case errors.Is(err, attachments.ErrInvalidFilename):
		writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error(), nil)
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
