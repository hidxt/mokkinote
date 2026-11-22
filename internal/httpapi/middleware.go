package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
)

type ctxKey int

const (
	ctxKeyRequestID ctxKey = iota
	ctxKeyPrincipal
)

// RequestIDFromContext retrieves the request ID attached by RequestIDMiddleware.
func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

// PrincipalFromContext retrieves the authenticated principal attached by RequireAuth.
func PrincipalFromContext(ctx context.Context) *auth.AuthenticatedPrincipal {
	if v, ok := ctx.Value(ctxKeyPrincipal).(*auth.AuthenticatedPrincipal); ok {
		return v
	}
	return nil
}

// RequestIDMiddleware ensures every request has a clean correlation ID.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if reqID == "" || len(reqID) > 64 || strings.ContainsAny(reqID, "\r\n\t ") {
			reqID = auth.NewUUIDv7()
		}
		w.Header().Set("X-Request-ID", reqID)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// SecurityHeadersMiddleware applies baseline privacy/security headers to all API responses (SECURITY.md §3.3 / B3).
func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/healthz" {
			h.Set("Cache-Control", "private, no-store")
			h.Set("Pragma", "no-cache")
			h.Set("Expires", "0")
		}
		next.ServeHTTP(w, r)
	})
}

// RedactQuerySecrets masks sensitive query parameters (media_ticket, share_token, token) before logging (B3).
func RedactQuerySecrets(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	parts := strings.Split(rawQuery, "&")
	for i, part := range parts {
		k, _, hasEq := strings.Cut(part, "=")
		lowerK := strings.ToLower(strings.TrimSpace(k))
		if lowerK == "media_ticket" || lowerK == "share_token" || lowerK == "token" || lowerK == "setup_token" {
			if hasEq {
				parts[i] = k + "=[REDACTED]"
			} else {
				parts[i] = k + "=[REDACTED]"
			}
		}
	}
	return strings.Join(parts, "&")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Flush() {
	if fl, ok := sr.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// AccessLoggerMiddleware logs structured HTTP request metadata with sensitive query params redacted.
func AccessLoggerMiddleware(logger *slog.Logger, cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if logger == nil {
				return
			}
			logger.Info("http_request",
				"requestId", RequestIDFromContext(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"query", RedactQuerySecrets(r.URL.RawQuery),
				"status", rec.status,
				"durationMs", time.Since(start).Milliseconds(),
				"clientIp", cfg.ResolveClientIP(r),
			)
		})
	}
}

// RequireCookieCSRF enforces X-Requested-With: MokkiNote AND same-origin Origin/Referer
// whenever a state-changing auth endpoint uses the HttpOnly mokki_refresh cookie (SECURITY.md §3.3).
func RequireCookieCSRF(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !checkCookieCSRF(cfg, r) {
				writeError(w, r, http.StatusForbidden, "FORBIDDEN", "CSRF protection rejected request (missing X-Requested-With: MokkiNote or origin mismatch).", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func checkCookieCSRF(cfg *config.Config, r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != "MokkiNote" {
		return false
	}

	expectedHost := strings.ToLower(strings.TrimSpace(r.Host))
	expectedScheme := "http"
	if cfg.IsSecureRequest(r) {
		expectedScheme = "https"
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		return sameOrigin(origin, expectedScheme, expectedHost)
	}
	referer := strings.TrimSpace(r.Header.Get("Referer"))
	if referer != "" {
		return sameOrigin(referer, expectedScheme, expectedHost)
	}
	// If neither Origin nor Referer is present (e.g., same-origin non-browser client with X-Requested-With),
	// browsers always send Origin on cross-origin POST; custom header already triggers CORS preflight.
	return true
}

func sameOrigin(rawURL, expectedScheme, expectedHost string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, expectedScheme) {
		return false
	}
	return strings.EqualFold(u.Host, expectedHost)
}

// RequireAuth validates Bearer JWT or PAT and attaches AuthenticatedPrincipal to context.
func RequireAuth(authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := extractBearerToken(r)
			if token == "" {
				writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing bearer authorization token.", nil)
				return
			}
			principal, err := authSvc.AuthenticateBearer(r.Context(), token)
			if err != nil {
				writeServiceError(w, r, err)
				return
			}
			ctx := context.WithValue(r.Context(), ctxKeyPrincipal, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireJWTOnly blocks PAT credentials on high-privilege security operations (2FA, password, PAT management, bootstrap ack).
func RequireJWTOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		if p == nil {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required.", nil)
			return
		}
		if p.AuthMethod != "jwt" {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "This operation requires an interactive session token (PAT not permitted).", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin ensures the authenticated user has role ADMIN.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		if p == nil {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required.", nil)
			return
		}
		if p.Role != "ADMIN" {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Administrator role required.", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func extractBearerToken(r *http.Request) string {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) < 7 || !strings.EqualFold(authz[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(authz[7:])
}
