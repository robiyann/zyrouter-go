package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	stats "zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/constants"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/admin"
	"zyrouter/backend/internal/handlers/bansos"
	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlers/deployment"
	"zyrouter/backend/internal/handlers/mcp"
	"zyrouter/backend/internal/handlers/oauth"
	"zyrouter/backend/internal/handlers/shared"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/shutdown"
)

// Re-export TokenSaverConfig for root compatibility
type TokenSaverConfig = shared.TokenSaverConfig

// NewTokenSaverConfig re-exports shared.NewTokenSaverConfig.
func NewTokenSaverConfig(rtk, caveman, ponytail bool) *TokenSaverConfig {
	return shared.NewTokenSaverConfig(rtk, caveman, ponytail)
}

func requireEnabledOAuthProvider(provider string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := provider
		if id == "" {
			id = chi.URLParam(r, "provider")
		}
		if !providers.IsProviderEnabled(id) {
			handlerutil.WriteJSONError(w, http.StatusForbidden, "provider is disabled by ENABLED_PROVIDERS")
			return
		}
		handler(w, r)
	}
}

// SetupRoutes mounts all domain handlers on the provided router.
func SetupRoutes(r interface {
	Get(pattern string, handlerFn http.HandlerFunc)
	Post(pattern string, handlerFn http.HandlerFunc)
	Put(pattern string, handlerFn http.HandlerFunc)
	Delete(pattern string, handlerFn http.HandlerFunc)
	HandleFunc(pattern string, handlerFn http.HandlerFunc)
}, repo *db.Repo, ts *TokenSaverConfig) {
	chatH := chat.NewChatHandler(repo, ts)
	adminH := admin.NewAdminHandler(repo)
	adminH.SetChatTester(chatH)
	adminH.SetTokenSaver(ts)
	setupRoutesWithHandlers(r, repo, chatH, adminH)
}

func setupRoutesWithHandlers(r interface {
	Get(pattern string, handlerFn http.HandlerFunc)
	Post(pattern string, handlerFn http.HandlerFunc)
	Put(pattern string, handlerFn http.HandlerFunc)
	Delete(pattern string, handlerFn http.HandlerFunc)
	HandleFunc(pattern string, handlerFn http.HandlerFunc)
}, repo *db.Repo, chatH *chat.ChatHandler, adminH *admin.AdminHandler) {
	deploymentH := deployment.NewHandler(repo)
	oauthH := oauth.NewOAuthHandler(repo)

	// Admin CRUD & Governance Domain
	r.Get("/api/keys", adminH.HandleGetKeys)
	r.Post("/api/keys/{id}/reveal", adminH.HandleRevealKey)
	r.Post("/api/keys/{id}/rotate", adminH.HandleRotateKey)
	r.Post("/api/keys", adminH.HandleCreateKey)
	r.Put("/api/keys/{id}", adminH.HandleUpdateKey)
	r.Delete("/api/keys/{id}", adminH.HandleDeleteKey)

	r.Get("/api/providers", adminH.HandleGetProviders)
	r.Post("/api/providers", adminH.HandleCreateProvider)
	r.Post("/api/providers/bulk-create", adminH.HandleBulkCreateProviderConnections)
	r.Post("/api/providers/bulk-update", adminH.HandleBulkUpdateProviderConnections)
	r.Get("/api/providers/{id}", adminH.HandleGetProvider)
	r.Put("/api/providers/{id}", adminH.HandleUpdateProvider)
	r.Delete("/api/providers/{id}", adminH.HandleDeleteProvider)
	r.Get("/api/providers/{id}/models", adminH.HandleFetchProviderConnectionModels)
	r.Delete("/api/providers/{id}/models", adminH.HandleDeleteProviderInventoryModel)
	r.Post("/api/providers/{id}/models/bulk-delete", adminH.HandleBulkDeleteProviderInventoryModels)
	r.Post("/api/providers/{id}/models/context", adminH.HandleSetModelContext)
	r.Post("/api/providers/{id}/test-model", adminH.HandleTestProviderModel)
	r.Post("/api/providers/{id}/test-gzip", adminH.HandleTestProviderGzip)
	r.Get("/api/providers/{id}/error-rules", adminH.HandleGetProviderErrorRules)
	r.Put("/api/providers/{id}/error-rules", adminH.HandleUpdateProviderErrorRules)
	r.Get("/api/providers/{id}/effort-rules", adminH.HandleEffortRules)
	r.Put("/api/providers/{id}/effort-rules", adminH.HandleEffortRules)
	r.Post("/api/providers/{id}/health-check", adminH.HandleHealthCheckProviderConnections)
	r.Post("/api/providers/{id}/connections/bulk-delete", adminH.HandleBulkDeleteProviderConnections)
	r.Get("/api/providers/{id}/connections", adminH.HandleListConnections)
	r.Post("/api/providers/{id}/connections/actions", adminH.HandleConnectionAction)
	r.Post("/api/providers/{id}/pauses/retry", adminH.HandleRetryPause)
	r.Get("/api/combos", adminH.HandleGetCombos)
	r.Post("/api/combos", adminH.HandleCreateCombo)
	r.Put("/api/combos/{id}", adminH.HandleUpdateCombo)
	r.Delete("/api/combos/{id}", adminH.HandleDeleteCombo)

	r.Get("/api/settings", adminH.HandleGetSettings)
	r.Put("/api/settings", adminH.HandleUpdateSettings)
	r.Post("/api/settings", adminH.HandleUpdateSettings)
	r.Get("/api/settings/database", adminH.HandleExportDatabase)
	r.Post("/api/settings/database", adminH.HandleImportDatabase)
	r.Get("/api/proxy-pools", adminH.HandleGetProxyPools)
	r.Get("/api/auth-logs", adminH.HandleGetAuthLogs)
	r.Post("/api/proxy-pools", adminH.HandleCreateProxyPool)
	r.Post("/api/proxy-pools/bulk-delete", adminH.HandleBulkDeleteProxyPools)
	r.Post("/api/proxy-pools/bulk-test", adminH.HandleBulkTestProxyPools)
	r.Delete("/api/proxy-pools/{id}", adminH.HandleDeleteProxyPool)
	r.Post("/api/proxy-pools/{id}/test", adminH.HandleTestProxyPool)
	r.Get("/api/model-aliases", adminH.HandleGetModelAliases)
	r.Post("/api/model-aliases", adminH.HandleSetModelAlias)
	r.Post("/api/model-aliases/bulk-create", adminH.HandleBulkCreateModelAliases)
	r.Post("/api/model-aliases/bulk-delete", adminH.HandleBulkDeleteModelAliases)
	r.Put("/api/model-aliases/{alias}", adminH.HandleSetModelAlias)
	r.Delete("/api/model-aliases/{alias}", adminH.HandleDeleteModelAlias)
	r.Post("/api/model-aliases/{alias}/test", adminH.HandleTestModelAlias)

	r.Get("/api/custom-models", adminH.HandleGetCustomModels)
	r.Post("/api/custom-models", adminH.HandleAddCustomModel)
	r.Delete("/api/custom-models", adminH.HandleDeleteCustomModel)
	r.Delete("/api/custom-models/{key}", adminH.HandleDeleteCustomModel)
	r.Get("/api/models/custom", adminH.HandleGetCustomModels)
	r.Post("/api/models/custom", adminH.HandleAddCustomModel)
	r.Delete("/api/models/custom", adminH.HandleDeleteCustomModel)

	r.Get("/api/provider-nodes", adminH.HandleGetProviderNodes)
	r.Post("/api/provider-nodes", adminH.HandleCreateProviderNode)
	r.Put("/api/provider-nodes/{id}", adminH.HandleUpdateProviderNode)
	r.Delete("/api/provider-nodes/{id}", adminH.HandleDeleteProviderNode)
	r.Post("/api/provider-nodes/validate", adminH.HandleValidateProviderNode)
	r.Get("/api/provider-prefixes", adminH.HandleGetProviderPrefixes)
	r.Post("/api/provider-prefixes", adminH.HandleSetProviderPrefix)
	r.Put("/api/provider-prefixes", adminH.HandleSetProviderPrefix)
	r.Delete("/api/provider-prefixes/{provider}", adminH.HandleDeleteProviderPrefix)
	r.Delete("/api/provider-prefixes", adminH.HandleDeleteProviderPrefix)

	// Chat, Version & Models Domain
	r.Get("/version", chatH.HandleVersion)
	r.Get("/api/version", chatH.HandleVersion)
	r.Get("/api/version/check", chatH.HandleCheckUpdate)
	r.Post("/api/version/update", chatH.HandleTriggerUpdate)
	r.Get("/models", chatH.HandleModels)
	r.Get("/v1/models", chatH.HandleModels)
	r.Get("/models/info", chatH.HandleModelsInfo)
	r.Get("/v1/models/info", chatH.HandleModelsInfo)
	r.Get("/models/{kind}", chatH.HandleModelsByKind)
	r.Get("/v1/models/{kind}", chatH.HandleModelsByKind)
	r.Post("/chat/completions", chatH.HandleChatCompletions)
	r.Post("/v1/chat/completions", chatH.HandleChatCompletions)
	r.Post("/responses", chatH.HandleResponses)
	r.Post("/v1/responses", chatH.HandleResponses)
	r.Post("/messages", chatH.HandleMessages)
	r.Post("/v1/messages", chatH.HandleMessages)
	r.Post("/messages/count_tokens", chatH.HandleCountTokens)
	r.Post("/v1/messages/count_tokens", chatH.HandleCountTokens)
	r.Post("/systemone", chatH.HandleSystemOne)
	r.Post("/v1/systemone", chatH.HandleSystemOne)
	r.Post("/api/chat", chatH.HandleOllamaChat)

	// Proxy Pool Deploy Domain
	r.Post("/api/proxy-pools/vercel-deploy", deploymentH.HandleVercelDeploy)
	r.Post("/api/proxy-pools/vercel-deploy/jobs", deploymentH.HandleCreateVercelDeployJob)
	r.Get("/api/proxy-pools/vercel-deploy/jobs", deploymentH.HandleGetVercelDeployJobs)
	r.Get("/api/proxy-pools/vercel-deploy/jobs/{id}", deploymentH.HandleGetVercelDeployJob)
	r.Get("/api/proxy-pools/vercel-deploy/jobs/{id}/stream", deploymentH.HandleVercelDeployJobStream)
	r.Post("/api/proxy-pools/vercel-deploy/jobs/{id}/cancel", deploymentH.HandleCancelVercelDeployJob)
	r.Post("/api/proxy-pools/deno-deploy", deploymentH.HandleDenoDeploy)
	r.Post("/api/proxy-pools/cloudflare-deploy", deploymentH.HandleCloudflareDeploy)
	r.Post("/proxy-pools/vercel-deploy", deploymentH.HandleVercelDeploy)
	r.Post("/proxy-pools/deno-deploy", deploymentH.HandleDenoDeploy)
	r.Post("/proxy-pools/cloudflare-deploy", deploymentH.HandleCloudflareDeploy)
	// OAuth & Import Tokens Domain
	r.Post("/api/oauth/{provider}/import", requireEnabledOAuthProvider("", oauthH.HandleOAuthImport))
	r.Get("/api/oauth/{provider}/authorize", requireEnabledOAuthProvider("", oauthH.HandleOAuthAuthorize))
	r.Post("/api/oauth/{provider}/exchange", requireEnabledOAuthProvider("", oauthH.HandleOAuthExchange))
	r.Post("/api/oauth/github/device-code", requireEnabledOAuthProvider("github", oauthH.HandleGitHubDeviceCode))
	r.Post("/api/oauth/github/poll", requireEnabledOAuthProvider("github", oauthH.HandleGitHubPoll))
	r.Get("/api/oauth/{provider}/device-code", requireEnabledOAuthProvider("", oauthH.HandleOAuthDeviceCode))
	r.Post("/api/oauth/{provider}/device-code", requireEnabledOAuthProvider("", oauthH.HandleOAuthDeviceCode))
	r.Post("/api/oauth/{provider}/poll", requireEnabledOAuthProvider("", oauthH.HandleOAuthDevicePoll))
	r.Get("/api/oauth/cursor/auto-import", requireEnabledOAuthProvider("cursor", oauthH.HandleCursorAutoImport))
	r.Get("/api/oauth/kiro/social-authorize", requireEnabledOAuthProvider("kiro", oauthH.HandleOAuthKiroSocialAuthorize))
	r.Post("/api/oauth/kiro/social-exchange", requireEnabledOAuthProvider("kiro", oauthH.HandleOAuthKiroSocialExchange))
	r.Post("/api/oauth/codex/bulk-import", requireEnabledOAuthProvider("codex", oauthH.HandleOAuthCodexBulkImport))

	// Live Console Logs Domain (dashboard "Monitor Console Log")
	r.Get("/translator/console-logs", HandleConsoleLogsGet)
	r.Delete("/translator/console-logs", HandleConsoleLogsDelete)
	r.Get("/translator/console-logs/stream", HandleConsoleLogsStream)

	// Usage Real-time SSE Stream & Stats Domain (dashboard topology animation + recent requests)
	r.Get("/usage/stream", HandleUsageStream(repo))
	r.Get("/api/usage/stream", HandleUsageStream(repo))
	r.Get("/usage/stats", HandleUsageStats(repo))
	r.Get("/api/usage/stats", HandleUsageStats(repo))
	r.Get("/api/usage/history", HandleUsageHistory(repo))
	r.Get("/api/system/overview", HandleSystemOverview(repo))
	r.Get("/api/topology/map", HandleTopologyMap(repo))

	// Debug Tracing Domain (p50/p95 latency per provider+model)
	r.Get("/debug/traces", HandleDebugTraces)
}

// SetupServerRouter mounts public endpoints (/health, /api/hello) and
// API-key protected routes (all engine + admin routes) on the chi router.
// It returns the admin handler so the caller can start its background work.
func SetupServerRouter(r chi.Router, repo *db.Repo, ts *TokenSaverConfig) *admin.AdminHandler {
	r.Use(middleware.CORS)
	decompress := middleware.DecompressRequest(middleware.DefaultMaxBodySize)

	chatH := chat.NewChatHandler(repo, ts)
	adminH := admin.NewAdminHandler(repo)
	adminH.SetChatTester(chatH)
	adminH.SetTokenSaver(ts)
	// Public (unauthenticated) endpoints
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
		w.Write([]byte(`{"status":"ok"}`))
	})

	r.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			w.Write([]byte(`{"status":"ok","message":"hello"}`))
		}
	})

	r.With(decompress).Post("/api/auth/login", HandleAuthLogin(repo))
	logoutHandler := middleware.RequireBrowserCSRF(HandleAuthLogout())
	r.Post("/api/auth/logout", logoutHandler.ServeHTTP)
	r.Get("/api/auth/status", HandleAuthStatus(repo))

	counts := stats.NewStats(repo)
	shutdown.OnExit(counts.Flush)
	bansos.NewHandler(repo, counts, func(key *models.APIKey) ([]bansos.Model, error) {
		list, err := chatH.ListKeyModels(key)
		out := make([]bansos.Model, len(list))
		for i, m := range list {
			out[i] = bansos.Model{ID: m.ID, Context: m.ContextLength}
		}
		return out, err
	}).Mount(r)

	mcp.NewHandler(repo, chatH, r).Mount(r)

	limiter := middleware.NewBansosLimiter()
	counts.OnResult = limiter.Result
	if err := adminH.SetBansosLimiter(limiter); err != nil {
		log.Error("bansos", "could not load the banned addresses", "error", err)
	}

	// API-key / Dashboard session protected domain routes
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAdminAccess(repo))
		r.Use(middleware.RequireBrowserCSRF)
		// Before decompress, which reads the body.
		r.Use(limiter.Limit)
		r.Use(counts.Track)
		r.Use(decompress)
		r.Post("/api/auth/change-password", HandleAuthChangePassword(repo))
		r.Get("/api/admin/account-types", adminH.HandleGetAccountTypes)
		r.Post("/api/admin/account-types", adminH.HandleUpsertAccountType)
		r.Put("/api/admin/account-types/{id}", adminH.HandleUpsertAccountType)
		r.Delete("/api/admin/account-types/{id}", adminH.HandleDeleteAccountType)
		r.Get("/api/admin/account-types/{id}/models", adminH.HandleGetAccountTypeModels)
		r.Post("/api/admin/account-types/{id}/models", adminH.HandleSetAccountTypeModels)
		r.Post("/api/admin/model-policy/preview", adminH.HandlePreviewModelPolicy)
		r.Get("/api/admin/bansos-visitors", adminH.HandleBansosVisitors)
		r.Post("/api/admin/bansos-bans", adminH.HandleBanBansosIP)
		r.Delete("/api/admin/bansos-bans", adminH.HandleUnbanBansosIP)
		r.Get("/api/admin/bansos", adminH.HandleListBansos)
		r.Post("/api/admin/bansos", adminH.HandleCreateBansos)
		r.Put("/api/admin/bansos/{id}", adminH.HandleUpdateBansos)
		r.Delete("/api/admin/bansos/{id}", adminH.HandleDeleteBansos)
		r.Post("/api/admin/bansos/{id}/rotate", adminH.HandleRotateBansosKey)
		r.Post("/api/admin/ai-token", HandleCreateAIToken)
		r.Get("/api/admin/mcp-keys", adminH.HandleListMcpKeys)
		r.Post("/api/admin/mcp-keys", adminH.HandleCreateMcpKey)
		r.Delete("/api/admin/mcp-keys/{id}", adminH.HandleDeleteMcpKey)
		r.Get("/api/admin/security/summary", adminH.HandleSecuritySummary)
		// Health reset endpoint for the admin dashboard.
		r.Post("/admin/health/reset", func(w http.ResponseWriter, r *http.Request) {
			provider := r.URL.Query().Get("provider")
			model := r.URL.Query().Get("model")
			if err := repo.ResetProviderHealth(provider, model); err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			chatH.ResetPool(provider, model)
			w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
			json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		})
		setupRoutesWithHandlers(r, repo, chatH, adminH)
	})
	return adminH
}
