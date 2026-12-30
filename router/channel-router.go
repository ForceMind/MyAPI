package router

import (
	"net/http"

	"github.com/ForceMind/MyAPI/controller"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/service/authz"
	"github.com/gin-gonic/gin"
)

type permissionRoute struct {
	method     string
	path       string
	permission authz.Permission
	middleware []gin.HandlerFunc
	rateLimit  func() func(*gin.Context)
	handler    gin.HandlerFunc
}

func registerChannelRoutes(apiRouter *gin.RouterGroup) {
	channelRoute := apiRouter.Group("/channel")
	channelRoute.Use(middleware.AdminAuth())
	registerChannelQuotaAlertRoutes(channelRoute)

	channelRoute.POST("/:id/key",
		middleware.RootAuth(),
		middleware.CriticalRateLimit(),
		middleware.DisableCache(),
		middleware.SecureVerificationRequired(),
		controller.GetChannelKey,
	)

	for _, route := range channelPermissionRoutes {
		handlers := []gin.HandlerFunc{middleware.RequirePermission(route.permission)}
		handlers = append(handlers, route.middleware...)
		if route.rateLimit != nil {
			handlers = append(handlers, route.rateLimit())
		}
		handlers = append(handlers, route.handler)
		channelRoute.Handle(route.method, route.path, handlers...)
	}
}

var channelPermissionRoutes = []permissionRoute{
	{method: http.MethodGet, path: "/model-discovery/:id", permission: authz.ChannelRead, middleware: []gin.HandlerFunc{middleware.DisableCache()}, handler: controller.GetChannelModelDiscovery},
	{method: http.MethodPost, path: "/model-discovery/:id", permission: authz.ChannelOperate, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.RefreshChannelModelDiscovery},
	{method: http.MethodGet, path: "/", permission: authz.ChannelRead, handler: controller.GetAllChannels},
	{method: http.MethodGet, path: "/quota/changes", permission: authz.ChannelRead, handler: controller.GetChannelQuotaChanges},
	{method: http.MethodGet, path: "/quota/status", permission: authz.ChannelRead, handler: controller.GetChannelQuotaSamplingStatus},
	{method: http.MethodGet, path: "/search", permission: authz.ChannelRead, handler: controller.SearchChannels},
	{method: http.MethodGet, path: "/models", permission: authz.ChannelRead, handler: controller.ChannelListModels},
	{method: http.MethodGet, path: "/models_enabled", permission: authz.ChannelRead, handler: controller.EnabledListModels},
	{method: http.MethodGet, path: "/ops", permission: authz.ChannelRead, handler: controller.GetChannelOps},
	{method: http.MethodGet, path: "/routing-preview", permission: authz.ChannelRead, handler: controller.GetChannelRoutingPreview},
	{method: http.MethodGet, path: "/distribution", permission: authz.ChannelRead, middleware: []gin.HandlerFunc{middleware.DisableCache()}, handler: controller.GetChannelDistribution},
	{method: http.MethodGet, path: "/:id/codex/refresh/history", permission: authz.ChannelRead, middleware: []gin.HandlerFunc{middleware.DisableCache()}, handler: controller.GetCodexRefreshHistory},
	{method: http.MethodGet, path: "/:id", permission: authz.ChannelRead, handler: controller.GetChannel},
	{method: http.MethodGet, path: "/test", permission: authz.ChannelOperate, handler: controller.TestAllChannels},
	{method: http.MethodGet, path: "/test/:id", permission: authz.ChannelOperate, middleware: []gin.HandlerFunc{middleware.DisableCache()}, handler: controller.TestChannel},
	{method: http.MethodPost, path: "/test/:id", permission: authz.ChannelOperate, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.TestChannel},
	{method: http.MethodGet, path: "/update_balance", permission: authz.ChannelOperate, handler: controller.UpdateAllChannelsBalance},
	{method: http.MethodGet, path: "/update_balance/:id", permission: authz.ChannelOperate, handler: controller.UpdateChannelBalance},
	{method: http.MethodGet, path: "/:id/quota/history", permission: authz.ChannelRead, handler: controller.GetChannelQuotaHistory},
	{method: http.MethodPost, path: "/", permission: authz.ChannelSensitiveWrite, handler: controller.AddChannel},
	{method: http.MethodPut, path: "/", permission: authz.ChannelWrite, handler: controller.UpdateChannel},
	{method: http.MethodPost, path: "/status/batch", permission: authz.ChannelOperate, handler: controller.BatchUpdateChannelStatus},
	{method: http.MethodPost, path: "/:id/status", permission: authz.ChannelOperate, handler: controller.UpdateChannelStatus},
	{method: http.MethodDelete, path: "/disabled", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteDisabledChannel},
	{method: http.MethodPost, path: "/tag/disabled", permission: authz.ChannelOperate, handler: controller.DisableTagChannels},
	{method: http.MethodPost, path: "/tag/enabled", permission: authz.ChannelOperate, handler: controller.EnableTagChannels},
	{method: http.MethodPut, path: "/tag", permission: authz.ChannelWrite, handler: controller.EditTagChannels},
	{method: http.MethodDelete, path: "/:id", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteChannel},
	{method: http.MethodPost, path: "/batch", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteChannelBatch},
	{method: http.MethodPost, path: "/fix", permission: authz.ChannelOperate, handler: controller.FixChannelsAbilities},
	{method: http.MethodGet, path: "/fetch_models/:id", permission: authz.ChannelOperate, handler: controller.FetchUpstreamModels},
	{method: http.MethodPost, path: "/fetch_models", permission: authz.ChannelSensitiveWrite, handler: controller.FetchModels},
	{method: http.MethodPost, path: "/codex/oauth/start", permission: authz.ChannelSensitiveWrite, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.StartCodexOAuth},
	{method: http.MethodPost, path: "/codex/oauth/complete", permission: authz.ChannelSensitiveWrite, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.CompleteCodexOAuth},
	{method: http.MethodPost, path: "/:id/codex/oauth/start", permission: authz.ChannelSensitiveWrite, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.StartCodexOAuthForChannel},
	{method: http.MethodPost, path: "/:id/codex/oauth/complete", permission: authz.ChannelSensitiveWrite, middleware: []gin.HandlerFunc{middleware.DisableCache(), middleware.DashboardSessionOriginGuard()}, rateLimit: middleware.CriticalRateLimit, handler: controller.CompleteCodexOAuthForChannel},
	{method: http.MethodPost, path: "/:id/codex/refresh", permission: authz.ChannelSensitiveWrite, handler: controller.RefreshCodexChannelCredential},
	{
		method: http.MethodGet, path: "/codex/local-auth/status", permission: authz.ChannelSensitiveWrite,
		middleware: []gin.HandlerFunc{middleware.RootAuth(), middleware.DisableCache(), middleware.CriticalRateLimit()},
		handler:    controller.GetCodexLocalAuthStatus,
	},
	{
		method: http.MethodPost, path: "/codex/local-auth/import", permission: authz.ChannelSensitiveWrite,
		middleware: []gin.HandlerFunc{middleware.RootAuth(), middleware.DisableCache(), middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), middleware.CodexLocalImportVerificationRequired()},
		handler:    controller.ImportCodexLocalAuth,
	},
	{
		method: http.MethodPost, path: "/:id/codex/local-auth/import", permission: authz.ChannelSensitiveWrite,
		middleware: []gin.HandlerFunc{middleware.RootAuth(), middleware.DisableCache(), middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), middleware.CodexLocalImportVerificationRequired()},
		handler:    controller.ImportCodexLocalAuthForChannel,
	},
	{method: http.MethodGet, path: "/:id/codex/usage", permission: authz.ChannelRead, handler: controller.GetCodexChannelUsage},
	{method: http.MethodGet, path: "/:id/codex/usage/history", permission: authz.ChannelRead, handler: controller.GetCodexChannelUsageHistory},
	{method: http.MethodGet, path: "/:id/codex/usage/reset-credits", permission: authz.ChannelRead, handler: controller.GetCodexChannelRateLimitResetCredits},
	{method: http.MethodPost, path: "/:id/codex/usage/reset", permission: authz.ChannelOperate, handler: controller.ResetCodexChannelUsage},
	{method: http.MethodPost, path: "/ollama/pull", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModel},
	{method: http.MethodPost, path: "/ollama/pull/stream", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModelStream},
	{method: http.MethodDelete, path: "/ollama/delete", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaDeleteModel},
	{method: http.MethodGet, path: "/ollama/version/:id", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaVersion},
	{method: http.MethodPost, path: "/batch/tag", permission: authz.ChannelWrite, handler: controller.BatchSetChannelTag},
	{method: http.MethodGet, path: "/tag/models", permission: authz.ChannelRead, handler: controller.GetTagModels},
	{method: http.MethodPost, path: "/copy/:id", permission: authz.ChannelSensitiveWrite, handler: controller.CopyChannel},
	{method: http.MethodPost, path: "/multi_key/manage", permission: authz.ChannelOperate, handler: controller.ManageMultiKeys},
	{method: http.MethodPost, path: "/upstream_updates/apply", permission: authz.ChannelWrite, handler: controller.ApplyChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/apply_all", permission: authz.ChannelWrite, handler: controller.ApplyAllChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect", permission: authz.ChannelOperate, handler: controller.DetectChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect_all", permission: authz.ChannelOperate, handler: controller.DetectAllChannelUpstreamModelUpdates},
}
