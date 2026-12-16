package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/controller"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/logger"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/oauth"
	perfmetrics "github.com/ForceMind/MyAPI/pkg/perf_metrics"
	"github.com/ForceMind/MyAPI/relay"
	kitutil "github.com/ForceMind/MyAPI/relaykit/relayconvert/kitutil"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/router"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/service/authz"
	_ "github.com/ForceMind/MyAPI/setting/performance_setting"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	_ "net/http/pprof"
)

//go:embed web/dist
var buildFS embed.FS

//go:embed web/dist/index.html
var indexPage []byte

const desktopShutdownFrame = "shutdown\n"

func readDesktopShutdown(input io.Reader) bool {
	frame, err := io.ReadAll(io.LimitReader(input, int64(len(desktopShutdownFrame)+1)))
	return err == nil && string(frame) == desktopShutdownFrame
}

func main() {
	if handled, code := handleEditionCompatibilityCommand(os.Args[1:], os.Stdout); handled {
		os.Exit(code)
	}
	desktopService := os.Getenv("MYAPI_DESKTOP_SERVICE")
	desktopOwned := desktopService == "signal" || desktopService == "stdin"
	var desktopStop <-chan struct{}
	if desktopService == "stdin" {
		stop := make(chan struct{})
		desktopStop = stop
		go func() {
			if readDesktopShutdown(os.Stdin) {
				close(stop)
			}
		}()
	}
	quit := make(chan os.Signal, 1)
	if desktopOwned {
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	}
	defer signal.Stop(quit)
	var shutdownErr error
	startTime := time.Now()
	kitutil.SetLogging(common.SysLog, func(message string) {
		logger.LogError(nil, message)
	})
	kitutil.SetSystemErrorLogging(common.SysError)

	err := InitResources()
	if err != nil {
		common.FatalLog("failed to initialize resources: " + err.Error())
		return
	}

	common.SysLog("MyAPI " + common.Version + " started")
	if os.Getenv("GIN_MODE") != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
	if common.DebugEnabled {
		common.SysLog("running in debug mode")
	}

	kitutil.Debug.Store(common.DebugEnabled)

	defer func() {
		err := model.CloseDB()
		if err != nil {
			common.FatalLog("failed to close database: " + err.Error())
		}
		if desktopOwned && shutdownErr != nil {
			common.FatalLog("desktop service shutdown: " + shutdownErr.Error())
		}
		common.SysLog("server exited")
	}()

	if common.RedisEnabled {
		// for compatibility with old versions
		common.MemoryCacheEnabled = true
	}
	if common.MemoryCacheEnabled {
		common.SysLog("memory cache enabled")
		common.SysLog(fmt.Sprintf("sync frequency: %d seconds", common.SyncFrequency))

		// Add panic recovery and retry for InitChannelCache
		func() {
			defer func() {
				if r := recover(); r != nil {
					common.SysLog(fmt.Sprintf("InitChannelCache panic: %v, retrying once", r))
					// Retry once
					_, _, fixErr := model.FixAbility()
					if fixErr != nil {
						common.FatalLog(fmt.Sprintf("InitChannelCache failed: %s", fixErr.Error()))
					}
				}
			}()
			model.InitChannelCache()
		}()

		go model.SyncChannelCache(common.SyncFrequency)
	}

	// Warm pricing after channel cache initialization so Advanced Custom
	// endpoint inference can read cached route settings on first request.
	model.GetPricing()

	// 热更新配置
	go model.SyncOptions(common.SyncFrequency)

	// 周期性重载授权策略，保证多节点/多 master 部署下权限变更能传播到每个实例
	go authz.StartPolicySync(common.SyncFrequency)

	// 数据看板
	go model.UpdateQuotaData()

	// The legacy updater and the normalized quota sampler both query provider
	// balances. Prefer the bounded system-task sampler when it is enabled so an
	// installation that keeps the legacy variable during migration does not
	// duplicate upstream requests and snapshots.
	if service.UpstreamAcceptanceModeEnabled() {
		common.SysLog("upstream acceptance mode pauses the legacy channel updater")
	} else if os.Getenv("CHANNEL_UPDATE_FREQUENCY") != "" &&
		!strings.EqualFold(strings.TrimSpace(os.Getenv("CHANNEL_QUOTA_SYNC_ENABLED")), "true") {
		frequency, err := strconv.Atoi(os.Getenv("CHANNEL_UPDATE_FREQUENCY"))
		if err != nil {
			common.FatalLog("failed to parse CHANNEL_UPDATE_FREQUENCY: " + err.Error())
		}
		go controller.AutomaticallyUpdateChannels(frequency)
	} else if os.Getenv("CHANNEL_UPDATE_FREQUENCY") != "" {
		common.SysLog("CHANNEL_QUOTA_SYNC_ENABLED=true; skipping legacy CHANNEL_UPDATE_FREQUENCY updater")
	}

	// Codex credential auto-refresh check every 10 minutes, refresh when expires within 1 day
	service.StartCodexCredentialAutoRefreshTask()

	// Subscription quota reset task (daily/weekly/monthly/custom)
	service.StartSubscriptionQuotaResetTask()

	// Report this process as a system instance so the System Info page can show
	// all currently alive nodes in multi-instance deployments.
	service.StartSystemInstanceReporter()

	// Wire task polling adaptor factory (breaks service -> relay import cycle).
	// Must run before the system task runner starts: the async_task_poll handler
	// calls service.RunTaskPollingOnce, which needs this factory set.
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		a := relay.GetTaskAdaptor(platform)
		if a == nil {
			return nil
		}
		return a
	}

	// Register the periodic channel test, upstream model update, and async task
	// polling (Midjourney / Suno / video) jobs as scheduled system tasks
	// (DB-lease dedup across masters + run history), then start the runner that
	// schedules and executes them. Master-only execution and the UpdateTask
	// switch are enforced inside the runner and each handler's Enabled().
	controller.RegisterScheduledSystemTasks()
	service.StartChannelQuotaAlertDeliveryWorker()
	service.StartSystemTaskRunner()

	if common.BatchUpdateEnabled {
		common.SysLog("batch update enabled with interval " + strconv.Itoa(common.BatchUpdateInterval) + "s")
		model.InitBatchUpdater()
	}

	if os.Getenv("ENABLE_PPROF") == "true" {
		gopool.Go(func() {
			log.Println(http.ListenAndServe("0.0.0.0:8005", nil))
		})
		go common.Monitor()
		common.SysLog("pprof enabled")
	}

	err = common.StartPyroScope()
	if err != nil {
		common.SysError(fmt.Sprintf("start pyroscope error : %v", err))
	}

	// Initialize HTTP server
	server := gin.New()
	if err := middleware.ConfigureTrustedProxies(server); err != nil {
		common.FatalLog("failed to configure trusted proxies: " + err.Error())
		return
	}
	server.Use(gin.CustomRecovery(func(c *gin.Context, err any) {
		common.SysLog(fmt.Sprintf("panic detected: %v", err))
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": fmt.Sprintf("Panic detected, error: %v. Please submit an issue here: https://github.com/ForceMind/MyAPI/issues", err),
				"type":    types.ErrorTypeMyAPIPanic,
			},
		})
	}))
	// This will cause SSE not to work!!!
	//server.Use(gzip.Gzip(gzip.DefaultCompression))
	server.Use(middleware.RequestId())
	server.Use(middleware.Version())
	server.Use(middleware.I18n())
	server.Use(middleware.EditionGuard())
	middleware.SetUpLogger(server)
	InjectUmamiAnalytics()
	InjectGoogleAnalytics()

	// 设置路由
	router.SetRouter(server, router.WebAssets{
		BuildFS:   buildFS,
		IndexPage: indexPage,
	})
	var port = os.Getenv("PORT")
	if port == "" {
		port = strconv.Itoa(*common.Port)
	}
	listenAddress := ":" + port
	if bindAddress := strings.TrimSpace(os.Getenv("MYAPI_BIND_ADDRESS")); bindAddress != "" {
		listenAddress = net.JoinHostPort(bindAddress, port)
	}

	if os.Getenv(service.CodexSyncSocketEnv) != "" && middleware.CurrentEdition() != middleware.EditionFull {
		common.FatalLog("Codex sync is only available in Full")
		return
	}
	stopReverse, err := service.StartCodexReverseSync(middleware.CurrentEdition() == middleware.EditionFull)
	if err != nil {
		common.FatalLog(err.Error())
		return
	}
	defer stopReverse()
	codexSync, err := service.StartCodexSync()
	if err != nil {
		common.FatalLog("failed to start Codex sync: " + err.Error())
		return
	}
	if codexSync != nil {
		defer codexSync.Close()
	}

	readHeaderTimeoutSeconds := common.GetEnvOrDefault("HTTP_READ_HEADER_TIMEOUT_SECONDS", 30)
	var readHeaderTimeout time.Duration
	if readHeaderTimeoutSeconds > 0 {
		readHeaderTimeout = time.Duration(readHeaderTimeoutSeconds) * time.Second
	}

	srv := &http.Server{
		Addr:              listenAddress,
		Handler:           server,
		ReadHeaderTimeout: readHeaderTimeout,
		ConnState:         service.TrackLiveMonitorHTTPConnection,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			common.FatalLog("failed to start HTTP server: " + err.Error())
		}
	}()

	time.Sleep(100 * time.Millisecond)

	common.LogStartupSuccess(startTime, port)

	if !desktopOwned {
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	}
	select {
	case sig := <-quit:
		common.SysLog(fmt.Sprintf("received signal: %v, shutting down...", sig))
	case <-desktopStop:
		common.SysLog("received desktop shutdown command")
	}

	// SSE streams may run for minutes; give them time to finish before forced exit
	shutdownTimeout := time.Duration(common.GetEnvOrDefault("SHUTDOWN_TIMEOUT_SECONDS", 120)) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr = srv.Shutdown(ctx)
	if shutdownErr != nil {
		common.SysError(fmt.Sprintf("server forced to shutdown: %v", shutdownErr))
	}
	middleware.FlushFullContentLogs()
	// 内存中的看板数据保存入库，避免重启丢失未落库数据 (issue #5679)
	if common.DataExportEnabled || desktopOwned {
		if err := model.SaveQuotaDataCache(); err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
			common.SysError(err.Error())
		}
	}
}

func InjectUmamiAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("UMAMI_WEBSITE_ID") != "" {
		umamiSiteID := os.Getenv("UMAMI_WEBSITE_ID")
		umamiScriptURL := os.Getenv("UMAMI_SCRIPT_URL")
		if umamiScriptURL == "" {
			umamiScriptURL = "https://analytics.umami.is/script.js"
		}
		analyticsInjectBuilder.WriteString("<script defer src=\"")
		analyticsInjectBuilder.WriteString(umamiScriptURL)
		analyticsInjectBuilder.WriteString("\" data-website-id=\"")
		analyticsInjectBuilder.WriteString(umamiSiteID)
		analyticsInjectBuilder.WriteString("\"></script>")
	}
	analyticsInjectBuilder.WriteString("<!--Umami MyAPI-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--umami-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func InjectGoogleAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("GOOGLE_ANALYTICS_ID") != "" {
		gaID := os.Getenv("GOOGLE_ANALYTICS_ID")
		// Google Analytics 4 (gtag.js)
		analyticsInjectBuilder.WriteString("<script async src=\"https://www.googletagmanager.com/gtag/js?id=")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("\"></script>")
		analyticsInjectBuilder.WriteString("<script>")
		analyticsInjectBuilder.WriteString("window.dataLayer = window.dataLayer || [];")
		analyticsInjectBuilder.WriteString("function gtag(){dataLayer.push(arguments);}")
		analyticsInjectBuilder.WriteString("gtag('js', new Date());")
		analyticsInjectBuilder.WriteString("gtag('config', '")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("');")
		analyticsInjectBuilder.WriteString("</script>")
	}
	analyticsInjectBuilder.WriteString("<!--Google Analytics MyAPI-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--Google Analytics-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func InitResources() error {
	// Initialize resources here if needed
	// This is a placeholder function for future resource initialization
	err := godotenv.Load(".env")
	if err != nil {
		if common.DebugEnabled {
			common.SysLog("No .env file found, using default environment variables. If needed, please create a .env file and set the relevant variables.")
		}
	}

	// Reject an unknown edition before any database or background work starts.
	if err = middleware.ValidateEdition(); err != nil {
		return err
	}

	// 加载环境变量
	common.InitEnv()

	// Lite keeps local authentication and existing subscription benefits, but
	// cannot finish Full-only purchase flows or external OAuth login. Inspect
	// the actual primary before migrations, workers or HTTP admission begin.
	if middleware.IsLANEdition() {
		report := service.CheckEditionStartupConfiguration(context.Background(), os.Getenv("MYAPI_EDITION"), "lite")
		if report.ExitCode() != 0 {
			issues := append(append([]string{}, report.Blockers...), report.Unknowns...)
			return fmt.Errorf("Lite configuration check %s (%s); run my-api --edition-check=lite --json and resolve the listed conditions in Full before retrying", report.State, strings.Join(issues, ", "))
		}
	}

	logger.SetupLogger()

	// Initialize model settings
	ratio_setting.InitRatioSettings()

	service.InitHttpClient()

	service.InitTokenEncoders()

	// Verify the effective cache configuration before InitDB can migrate or
	// initialize persistent accounting state. InitDB's read-only batch preflight
	// uses this result; the worker admission check below remains a second guard.
	if err = common.InitRedisClient(); err != nil {
		return err
	}

	// Initialize SQL Database
	err = model.InitDB()
	if err != nil {
		common.FatalLog("failed to initialize database: " + err.Error())
		return err
	}
	if err = authz.Init(model.DB); err != nil {
		common.FatalLog("failed to initialize authorization: " + err.Error())
		return err
	}

	if _, err := service.InitializeCodexMigration(context.Background(), middleware.CurrentEdition() == middleware.EditionFull); err != nil {
		return fmt.Errorf("initialize Codex migration: %w", err)
	}

	model.CheckSetup()

	// Initialize options, should after model.InitDB()
	if common.IsMasterNode {
		if err := model.MigrateRetiredFrontendOptions(); err != nil {
			common.SysError("failed to migrate retired frontend options: " + err.Error())
		}
	}
	model.InitOptionMap()

	// 重启即生效：启动时按已保存的配置代重建磁盘缓存放置（目录/容量）。
	// 运行时的普通保存不做这一步——放置字段只在维护重建端点或此处生效。
	if _, err := common.RebuildDiskCache(); err != nil {
		common.SysError("failed to apply saved disk cache placement at startup: " + err.Error())
	}

	// 清理旧的磁盘缓存文件
	common.CleanupOldCacheFiles()

	// Initialize SQL Database
	err = model.InitLogDB()
	if err != nil {
		return err
	}

	// Resolve the batch writer before any background settlement/recovery worker
	// or HTTP admission can run. Missing cache never changes accounting mode.
	batchEnabled, err := service.ValidateQuotaBatchStartupConfiguration(model.DB, os.Getenv("BATCH_UPDATE_ENABLED"), common.RedisEnabled && common.RDB != nil)
	if err != nil {
		return err
	}
	common.BatchUpdateEnabled = batchEnabled

	perfmetrics.Init()

	// 启动系统监控
	common.StartSystemMonitor()

	// Initialize i18n
	err = i18n.Init()
	if err != nil {
		common.SysError("failed to initialize i18n: " + err.Error())
		// Don't return error, i18n is not critical
	} else {
		common.SysLog("i18n initialized with languages: " + strings.Join(i18n.SupportedLanguages(), ", "))
	}
	// Register user language loader for lazy loading
	i18n.SetUserLangLoader(model.GetUserLanguage)

	// Load custom OAuth providers from database
	err = oauth.LoadCustomProviders()
	if err != nil {
		common.SysError("failed to load custom OAuth providers: " + err.Error())
		// Don't return error, custom OAuth is not critical
	}

	service.StartAuthArtifactCleanup()

	return nil
}
