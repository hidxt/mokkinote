package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/niannian"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

// Services bundles optional M2+ domain services passed into the HTTP API server.
type Services struct {
	Sync        *msync.Service
	Notes       *notes.Service
	Attachments *attachments.Service
	Mindmaps    *mindmaps.Service
	Migration   *migration.Service
	AI          *ai.Service
	Niannian    *niannian.Service
	StaticDir   string
}

// Server wires MokkiNote's HTTP router and handlers.
type Server struct {
	cfg          *config.Config
	authSvc      *auth.Service
	syncSvc      *msync.Service
	notesSvc     *notes.Service
	attSvc       *attachments.Service
	mmSvc        *mindmaps.Service
	migSvc       *migration.Service
	aiSvc        *ai.Service
	niannianSvc  *niannian.Service
	migMu        sync.Mutex
	migLocalOpts map[string]migration.LocalOptions
	migUploads   map[string]migUploadSession
	staticDir    string
	logger       *slog.Logger
	router       chi.Router
}

// NewServer constructs the M1 HTTP API server (preserved for backward compatibility).
func NewServer(cfg *config.Config, authSvc *auth.Service, logger *slog.Logger) *Server {
	return NewServerWithServices(cfg, authSvc, Services{}, logger)
}

// NewServerWithServices constructs the full HTTP API server with M1 + M2 + M3 + v1.1 domain services.
func NewServerWithServices(cfg *config.Config, authSvc *auth.Service, svcs Services, logger *slog.Logger) *Server {
	s := &Server{
		cfg:          cfg,
		authSvc:      authSvc,
		syncSvc:      svcs.Sync,
		notesSvc:     svcs.Notes,
		attSvc:       svcs.Attachments,
		mmSvc:        svcs.Mindmaps,
		migSvc:       svcs.Migration,
		aiSvc:        svcs.AI,
		niannianSvc:  svcs.Niannian,
		migLocalOpts: make(map[string]migration.LocalOptions),
		migUploads:   make(map[string]migUploadSession),
		staticDir:    strings.TrimSpace(svcs.StaticDir),
		logger:       logger,
	}
	s.router = s.buildRouter()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(RequestIDMiddleware)
	r.Use(middleware.Recoverer)
	r.Use(SecurityHeadersMiddleware)
	r.Use(AccessLoggerMiddleware(s.logger, s.cfg))

	r.Get("/healthz", s.handleHealthz)

	r.Route("/api/v1", func(r chi.Router) {
		// Public minimal instance & bootstrap endpoints
		r.Get("/instance/info", s.handleInstanceInfo)
		r.Get("/bootstrap/status", s.handleBootstrapStatus)
		r.Post("/bootstrap/init", s.handleBootstrapInit)

		// Public auth endpoints
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/2fa/verify", s.handleVerifyTwoFactor)
		r.Post("/auth/refresh", s.handleRefresh)
		r.Post("/auth/logout", s.handleLogout)

		// Public share & attachment content endpoints (perform own Bearer/media_ticket/share_token checks)
		if s.notesSvc != nil {
			r.Get("/public/shares/{shareToken}", s.handleGetPublicShare)
		}
		if s.attSvc != nil {
			r.Get("/attachments/{attachmentId}/content", s.handleGetAttachmentContent)
			r.Head("/attachments/{attachmentId}/content", s.handleGetAttachmentContent)
		}

		// Authenticated endpoints (Bearer JWT or PAT)
		r.Group(func(r chi.Router) {
			r.Use(RequireAuth(s.authSvc))

			r.Get("/auth/me", s.handleGetMe)
			r.Patch("/auth/me", s.handleUpdateMe)
			r.Get("/me", s.handleGetMe)
			r.Patch("/me", s.handleUpdateMe)

			r.Get("/me/preferences", s.handleGetPreferences)
			r.Patch("/me/preferences", s.handleUpdatePreferences)

			r.Get("/auth/sessions", s.handleListSessions)
			r.Delete("/auth/sessions/{sessionId}", s.handleRevokeSession)
			r.Get("/auth/tokens", s.handleListPATs)
			r.Get("/auth/2fa/status", s.handleGetTwoFactorStatus)

			// M2 Notes, Comments, Links, Reactions, Shares, Tags, TagStyles, SavedFilters, Stats & Search
			if s.notesSvc != nil {
				r.Get("/notes", s.handleListNotes)
				r.Post("/notes", s.handleCreateNote)
				r.Get("/notes/{noteId}", s.handleGetNote)
				r.Patch("/notes/{noteId}", s.handleUpdateNote)
				r.Delete("/notes/{noteId}", s.handleDeleteNote)
				r.Post("/notes/{noteId}/restore", s.handleRestoreNote)

				r.Get("/notes/{noteId}/comments", s.handleListNoteComments)
				r.Post("/notes/{noteId}/comments", s.handleCreateNoteComment)
				r.Patch("/notes/{noteId}/comments/{commentId}", s.handleUpdateNoteComment)
				r.Delete("/notes/{noteId}/comments/{commentId}", s.handleDeleteNoteComment)

				r.Get("/notes/{noteId}/links", s.handleGetNoteLinks)
				r.Put("/notes/{noteId}/links", s.handleReplaceNoteLinks)

				r.Post("/notes/{noteId}/reactions", s.handleToggleNoteReaction)
				r.Delete("/notes/{noteId}/reactions/{reactionId}", s.handleDeleteNoteReaction)

				r.Get("/notes/{noteId}/shares", s.handleListNoteShares)
				r.Post("/notes/{noteId}/shares", s.handleCreateNoteShare)
				r.Patch("/notes/{noteId}/shares/{shareId}", s.handleUpdateNoteShare)
				r.Delete("/notes/{noteId}/shares/{shareId}", s.handleRevokeNoteShare)

				r.Get("/tags", s.handleListTags)
				r.Post("/tags/rename", s.handleRenameTag)
				r.Delete("/tags/{tagId}", s.handleDeleteTag)

				r.Get("/tag-styles", s.handleListTagStyles)
				r.Put("/tag-styles", s.handleUpsertTagStyle)
				r.Put("/tag-styles/{styleId}", s.handleUpdateTagStyle)
				r.Delete("/tag-styles/{styleId}", s.handleDeleteTagStyle)

				r.Get("/saved-filters", s.handleListSavedFilters)
				r.Post("/saved-filters", s.handleCreateSavedFilter)
				r.Patch("/saved-filters/{filterId}", s.handleUpdateSavedFilter)
				r.Delete("/saved-filters/{filterId}", s.handleDeleteSavedFilter)

				r.Get("/stats/calendar", s.handleCalendarStats)
				r.Get("/search", s.handleSearch)
			}

			// M2 Attachments
			if s.attSvc != nil {
				r.Get("/attachments", s.handleListAttachments)
				r.Post("/attachments", s.handleUploadAttachmentDirect)
				r.Post("/attachments/uploads", s.handleInitAttachmentUpload)
				r.Put("/attachments/uploads/{uploadId}/parts/{partNumber}", s.handleUploadAttachmentPart)
				r.Post("/attachments/uploads/{uploadId}/complete", s.handleCompleteAttachmentUpload)
				r.Delete("/attachments/uploads/{uploadId}", s.handleAbortAttachmentUpload)
				r.Delete("/attachments/unused", s.handlePurgeUnusedAttachments)
				r.Get("/attachments/{attachmentId}", s.handleGetAttachment)
				r.Patch("/attachments/{attachmentId}", s.handleUpdateAttachment)
				r.Delete("/attachments/{attachmentId}", s.handleDeleteAttachment)
				r.With(RequireJWTOnly).Post("/attachments/{attachmentId}/media-ticket", s.handleIssueMediaTicket)
			}

			// M2 Mindmaps
			if s.mmSvc != nil {
				r.Get("/mindmaps", s.handleListMindmaps)
				r.Post("/mindmaps", s.handleCreateMindmap)
				r.Get("/mindmaps/{mindmapId}", s.handleGetMindmap)
				r.Patch("/mindmaps/{mindmapId}", s.handleUpdateMindmap)
				r.Delete("/mindmaps/{mindmapId}", s.handleDeleteMindmap)
				r.Post("/mindmaps/{mindmapId}/restore", s.handleRestoreMindmap)
				r.Get("/mindmaps/{mindmapId}/links", s.handleGetMindmapLinks)
				r.Post("/mindmaps/{mindmapId}/export", s.handleExportMindmap)
			}

			// M2 Sync
			if s.syncSvc != nil {
				r.Get("/sync/changes", s.handleGetSyncChanges)
				r.Get("/sync/events", s.handleStreamSyncEvents)
			}

			// v1.1.0 Niannian ("念念") private user-scoped workspace
			if s.niannianSvc != nil {
				r.Get("/niannian/settings", s.handleGetNiannianSettings)
				r.Patch("/niannian/settings", s.handleUpdateNiannianSettings)

				r.Get("/niannian/moments", s.handleListNiannianMoments)
				r.Post("/niannian/moments", s.handleCreateNiannianMoment)
				r.Get("/niannian/moments/{momentId}", s.handleGetNiannianMoment)
				r.Patch("/niannian/moments/{momentId}", s.handleUpdateNiannianMoment)
				r.Delete("/niannian/moments/{momentId}", s.handleDeleteNiannianMoment)

				r.Post("/niannian/moments/{momentId}/chat", s.handleChatNiannianMoment)
				r.Post("/niannian/moments/{momentId}/diary:generate", s.handleGenerateNiannianDiary)
				r.Post("/niannian/moments/{momentId}/diary:save-note", s.handleSaveNiannianDiaryAsNote)

				r.Post("/niannian/transcribe", s.handleTranscribeNiannianAudio)

				r.Get("/niannian/memories", s.handleListNiannianMemories)
				r.Post("/niannian/memories", s.handleCreateNiannianMemory)
				r.Delete("/niannian/memories/{memoryId}", s.handleDeleteNiannianMemory)
			}

			// Admin read/management endpoints
			r.Group(func(r chi.Router) {
				r.Use(RequireAdmin)
				r.Get("/admin/settings", s.handleGetAdminSettings)
				r.Patch("/admin/settings", s.handleUpdateAdminSettings)
				r.Get("/admin/users", s.handleListAdminUsers)
				r.Post("/admin/users", s.handleCreateAdminUser)
				r.Get("/admin/users/{userId}", s.handleGetAdminUser)
				r.Patch("/admin/users/{userId}", s.handleUpdateAdminUser)

				if s.attSvc != nil {
					r.Get("/admin/storage/encryption", s.handleGetAdminStorageEncryption)
					r.Get("/admin/storage/encryption/jobs/{jobId}", s.handleGetAdminStorageEncryptionJob)
					r.Get("/admin/storage/encryption/jobs/{jobId}/events", s.handleStreamAdminStorageEncryptionJobEvents)
					r.With(RequireJWTOnly).Post("/admin/storage/encryption/toggle", s.handleToggleAdminStorageEncryption)
					r.With(RequireJWTOnly).Post("/admin/storage/encryption/jobs/{jobId}/retry", s.handleRetryAdminStorageEncryptionJob)
				}

				// v1.1.0 Admin BYOK Multimodal AI Provider endpoints: strictly ADMIN + JWT-only (PAT rejected with 403)
				if s.aiSvc != nil {
					r.Group(func(r chi.Router) {
						r.Use(RequireJWTOnly)

						r.Get("/admin/ai/providers", s.handleListAdminAIProviders)
						r.Post("/admin/ai/providers", s.handleCreateAdminAIProvider)
						r.Patch("/admin/ai/providers/{providerId}", s.handleUpdateAdminAIProvider)
						r.Delete("/admin/ai/providers/{providerId}", s.handleDeleteAdminAIProvider)
						r.Post("/admin/ai/providers/{providerId}/test", s.handleTestAdminAIProvider)
					})
				}

				// M3 Legacy Migration endpoints: strictly ADMIN + JWT-only (PAT rejected with 403)
				if s.migSvc != nil {
					r.Group(func(r chi.Router) {
						r.Use(RequireJWTOnly)

						r.Get("/admin/migrations/jobs", s.handleListMigrationJobs)
						r.Post("/admin/migrations/jobs", s.handleCreateMigrationJob)
						r.Get("/admin/migrations/jobs/{jobId}", s.handleGetMigrationJob)
						r.Delete("/admin/migrations/jobs/{jobId}", s.handleCleanupMigrationStaging)
						r.Post("/admin/migrations/jobs/{jobId}/source-path", s.handleMigrationSourcePath)
						r.Post("/admin/migrations/jobs/{jobId}/uploads", s.handleInitMigrationUpload)
						r.Post("/admin/migrations/jobs/{jobId}/uploads/init", s.handleInitMigrationUpload)
						r.Put("/admin/migrations/jobs/{jobId}/uploads/{uploadId}/parts/{partNumber}", s.handleUploadMigrationPart)
						r.Post("/admin/migrations/jobs/{jobId}/uploads/{uploadId}/complete", s.handleCompleteMigrationUpload)
						r.Put("/admin/migrations/jobs/{jobId}/chunks", s.handleUploadMigrationChunkDirect)
						r.Post("/admin/migrations/jobs/{jobId}/preflight", s.handlePreflightMigrationJob)
						r.Post("/admin/migrations/jobs/{jobId}/execute", s.handleExecuteMigrationJob)
						r.Get("/admin/migrations/jobs/{jobId}/events", s.handleStreamMigrationJobEvents)
						r.Get("/admin/migrations/jobs/{jobId}/report", s.handleGetMigrationReport)
						r.Post("/admin/migrations/jobs/{jobId}/cancel", s.handleCancelMigrationJob)
						r.Delete("/admin/migrations/jobs/{jobId}/staging", s.handleCleanupMigrationStaging)
					})
				}
			})

			// Interactive JWT-only security operations (PAT forbidden)
			r.Group(func(r chi.Router) {
				r.Use(RequireJWTOnly)

				r.Post("/auth/logout-all", s.handleLogoutAll)
				r.Post("/auth/password", s.handleChangePassword)
				r.Post("/auth/tokens", s.handleCreatePAT)
				r.Delete("/auth/tokens/{tokenId}", s.handleRevokePAT)

				r.Post("/auth/2fa/setup", s.handleSetupTwoFactor)
				r.Post("/auth/2fa/enable", s.handleEnableTwoFactor)
				r.Post("/auth/2fa/disable", s.handleDisableTwoFactor)
				r.Post("/auth/2fa/recovery-codes/regenerate", s.handleRegenerateRecoveryCodes)

				// Admin + JWT-only bootstrap recovery acknowledgement
				r.With(RequireAdmin).Post("/bootstrap/acknowledge-recovery", s.handleAcknowledgeRecovery)
			})
		})
	})

	// Optional SPA static hosting (connects with Dockerfile /app/web/dist per @architect #59).
	if s.staticDir != "" {
		if info, err := os.Stat(s.staticDir); err == nil && info.IsDir() {
			r.NotFound(s.handleSPAStatic)
		}
	}

	return r
}

func (s *Server) handleSPAStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "Endpoint not found.", nil)
		return
	}
	cleanRel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), string(os.PathSeparator))
	target := filepath.Join(s.staticDir, cleanRel)
	if absBase, err := filepath.Abs(s.staticDir); err == nil {
		if absTarget, err := filepath.Abs(target); err == nil {
			if rel, err := filepath.Rel(absBase, absTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				if info, err := os.Stat(absTarget); err == nil && !info.IsDir() {
					http.ServeFile(w, r, absTarget)
					return
				}
			}
		}
	}
	http.ServeFile(w, r, filepath.Join(s.staticDir, "index.html"))
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": config.AppVersion,
	})
}

func (s *Server) handleInstanceInfo(w http.ResponseWriter, r *http.Request) {
	info, err := s.authSvc.GetInstanceInfo(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, info)
}

func (s *Server) handleBootstrapStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.authSvc.GetBootstrapStatus(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleBootstrapInit(w http.ResponseWriter, r *http.Request) {
	var req auth.BootstrapInitRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	clientType := strings.TrimSpace(r.Header.Get("X-Client-Type"))
	if clientType == "" {
		clientType = "web"
	}
	res, err := s.authSvc.InitAdmin(
		r.Context(),
		req,
		s.cfg.ResolveClientIP(r),
		clientType,
		r.UserAgent(),
		s.cfg.IsSecureOrLoopback(r),
	)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	setRefreshCookie(w, res.RefreshToken, res.RefreshTokenExpiresAt, s.cfg.IsSecureRequest(r))
	writeJSON(w, r, http.StatusCreated, res)
}

func (s *Server) handleAcknowledgeRecovery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RecoveryKeyChecksum string `json:"recoveryKeyChecksum"`
		RecoveryKey         string `json:"recoveryKey"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	submitted := strings.TrimSpace(req.RecoveryKeyChecksum)
	if submitted == "" {
		submitted = strings.TrimSpace(req.RecoveryKey)
	}
	p := PrincipalFromContext(r.Context())
	if err := s.authSvc.AcknowledgeRecovery(r.Context(), p.UserID, submitted); err != nil {
		writeServiceError(w, r, err)
		return
	}
	st, err := s.authSvc.GetBootstrapStatus(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

type authSessionResponse struct {
	User                 auth.UserDTO `json:"user"`
	AccessToken          string       `json:"accessToken"`
	AccessTokenExpiresAt time.Time    `json:"accessTokenExpiresAt"`
	RefreshToken         *string      `json:"refreshToken"`
	SessionID            string       `json:"sessionId"`
}

func (s *Server) writeAuthSession(w http.ResponseWriter, r *http.Request, res *auth.AuthTokensResult, clientType string) {
	ct := strings.ToLower(strings.TrimSpace(clientType))
	isWeb := ct == "" || ct == "web" || ct == "pwa"

	var bodyRefresh *string
	if isWeb {
		setRefreshCookie(w, res.RefreshToken, res.RefreshTokenExpiresAt, s.cfg.IsSecureRequest(r))
	} else {
		rt := res.RefreshToken
		bodyRefresh = &rt
	}

	writeJSON(w, r, http.StatusOK, authSessionResponse{
		User:                 res.User,
		AccessToken:          res.AccessToken,
		AccessTokenExpiresAt: res.AccessTokenExpiresAt,
		RefreshToken:         bodyRefresh,
		SessionID:            res.SessionID,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"deviceName"`
		ClientType string `json:"clientType"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	clientType := req.ClientType
	if clientType == "" {
		clientType = r.Header.Get("X-Client-Type")
	}
	res, err := s.authSvc.Login(r.Context(), req.Username, req.Password, req.DeviceName, clientType, s.cfg.ResolveClientIP(r), r.UserAgent())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	s.writeAuthSession(w, r, res, clientType)
}

func (s *Server) handleVerifyTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChallengeToken string `json:"challengeToken"`
		Code           string `json:"code"`
		TOTPCode       string `json:"totpCode"`
		RecoveryCode   string `json:"recoveryCode"`
		Method         string `json:"method"`
		DeviceName     string `json:"deviceName"`
		ClientType     string `json:"clientType"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	challengeToken := extractBearerToken(r)
	if challengeToken == "" {
		challengeToken = strings.TrimSpace(req.ChallengeToken)
	}
	if challengeToken == "" {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing two-factor challenge token.", nil)
		return
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		code = strings.TrimSpace(req.TOTPCode)
	}
	if code == "" {
		code = strings.TrimSpace(req.RecoveryCode)
	}
	clientType := req.ClientType
	if clientType == "" {
		clientType = r.Header.Get("X-Client-Type")
	}
	res, err := s.authSvc.VerifyTwoFactor(r.Context(), challengeToken, code, req.DeviceName, clientType, s.cfg.ResolveClientIP(r), r.UserAgent())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	s.writeAuthSession(w, r, res, clientType)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}

	clientType := strings.TrimSpace(r.Header.Get("X-Client-Type"))
	refreshToken := strings.TrimSpace(req.RefreshToken)
	usedCookie := false
	if refreshToken == "" {
		c, err := r.Cookie(RefreshCookieName)
		if err == nil && strings.TrimSpace(c.Value) != "" {
			refreshToken = strings.TrimSpace(c.Value)
			usedCookie = true
		}
	}
	if usedCookie || refreshToken == "" {
		// Enforce CSRF guard on Cookie-based refresh (even if cookie missing, reject cross-site probes cleanly).
		if !checkCookieCSRF(s.cfg, r) {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "CSRF protection rejected refresh request.", nil)
			return
		}
	}
	if refreshToken == "" {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing refresh token.", nil)
		return
	}

	res, err := s.authSvc.Refresh(r.Context(), refreshToken, s.cfg.ResolveClientIP(r), r.UserAgent())
	if err != nil {
		clearRefreshCookie(w, s.cfg.IsSecureRequest(r))
		writeServiceError(w, r, err)
		return
	}
	if usedCookie {
		clientType = "web"
	} else if clientType == "" {
		clientType = "cli"
	}
	s.writeAuthSession(w, r, res, clientType)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	var sessionID string
	if bearer := extractBearerToken(r); bearer != "" {
		if p, err := s.authSvc.AuthenticateBearer(r.Context(), bearer); err == nil {
			sessionID = p.SessionID
		}
	}
	var refreshToken string
	if c, err := r.Cookie(RefreshCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		if !checkCookieCSRF(s.cfg, r) {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "CSRF protection rejected logout request.", nil)
			return
		}
		refreshToken = strings.TrimSpace(c.Value)
	}
	if sessionID == "" && refreshToken == "" {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required.", nil)
		return
	}
	if err := s.authSvc.Logout(r.Context(), sessionID, refreshToken); err != nil {
		writeServiceError(w, r, err)
		return
	}
	clearRefreshCookie(w, s.cfg.IsSecureRequest(r))
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	if err := s.authSvc.RevokeAllUserSessions(r.Context(), p.UserID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	clearRefreshCookie(w, s.cfg.IsSecureRequest(r))
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	u, err := s.authSvc.GetMe(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u)
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName *string `json:"displayName"`
		Email       *string `json:"email"`
		Bio         *string `json:"bio"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	u, err := s.authSvc.UpdateMe(r.Context(), p.UserID, req.DisplayName, req.Email, req.Bio)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		TOTPCode        string `json:"totpCode"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	if err := s.authSvc.ChangePassword(r.Context(), p.UserID, req.CurrentPassword, req.NewPassword, req.TOTPCode); err != nil {
		writeServiceError(w, r, err)
		return
	}
	clearRefreshCookie(w, s.cfg.IsSecureRequest(r))
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.authSvc.ListSessions(r.Context(), p.UserID, p.SessionID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	sessionID := chi.URLParam(r, "sessionId")
	if err := s.authSvc.RevokeSession(r.Context(), p.UserID, sessionID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	if sessionID == p.SessionID {
		clearRefreshCookie(w, s.cfg.IsSecureRequest(r))
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListPATs(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	items, err := s.authSvc.ListPATs(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreatePAT(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays *int     `json:"expiresInDays"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	var expiresAt *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays < 1 || *req.ExpiresInDays > 3650 {
			writeError(w, r, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "expiresInDays must be between 1 and 3650.", nil)
			return
		}
		t := time.Now().UTC().Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}
	p := PrincipalFromContext(r.Context())
	pat, err := s.authSvc.CreatePATWithScopes(r.Context(), p.UserID, req.Name, req.Scopes, expiresAt)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]any{
		"token": pat.Token,
		"pat":   pat,
	})
}

func (s *Server) handleRevokePAT(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	tokenID := chi.URLParam(r, "tokenId")
	if err := s.authSvc.RevokePAT(r.Context(), p.UserID, tokenID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	st, err := s.authSvc.GetTwoFactorStatus(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st)
}

func (s *Server) handleSetupTwoFactor(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	setup, err := s.authSvc.SetupTwoFactor(r.Context(), p.UserID, p.Username)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, setup)
}

func (s *Server) handleEnableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	codes, err := s.authSvc.EnableTwoFactor(r.Context(), p.UserID, req.Code)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

func (s *Server) handleDisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		Code            string `json:"code"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	if err := s.authSvc.DisableTwoFactor(r.Context(), p.UserID, p.SessionID, req.CurrentPassword, req.Code); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	p := PrincipalFromContext(r.Context())
	codes, err := s.authSvc.RegenerateRecoveryCodes(r.Context(), p.UserID, req.Code)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

func (s *Server) handleGetPreferences(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	prefs, err := s.authSvc.GetPreferences(r.Context(), p.UserID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, prefs.Revision))
	writeJSON(w, r, http.StatusOK, prefs)
}

func (s *Server) handleUpdatePreferences(w http.ResponseWriter, r *http.Request) {
	var patch auth.PreferencesPatch
	if err := decodeJSON(w, r, &patch, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "Malformed JSON request body.", nil)
		return
	}
	if patch.ExpectedRevision == 0 {
		if ifMatch := r.Header.Get("If-Match"); ifMatch != "" {
			rev, err := parseIfMatchRevision(ifMatch)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error(), nil)
				return
			}
			patch.ExpectedRevision = rev
		}
	}
	p := PrincipalFromContext(r.Context())
	prefs, err := s.authSvc.UpdatePreferences(r.Context(), p.UserID, patch)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, prefs.Revision))
	writeJSON(w, r, http.StatusOK, prefs)
}
