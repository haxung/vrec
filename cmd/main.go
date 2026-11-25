package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"vrec/internal/account"
	"vrec/internal/config"
	"vrec/internal/handler"
	"vrec/internal/middleware"
	"vrec/internal/repository"
	"vrec/internal/service"
	"vrec/internal/web"
	"vrec/pkg/logger"
)

var (
	path   = "config.toml"
	listen string
)

func parseCommand() {
	flag.StringVar(&path, "path", path, "server config path")
	flag.StringVar(&listen, "listen", "", "override HTTP listen address (host:port)")
	flag.Parse()
}

func main() {
	startupLog := logger.NewStartupLogger()
	parseCommand()

	cfg, err := config.Load(path)
	if err != nil {
		startupLog.Fatal("failed to load config", zap.Error(err))
	}

	zapLog, err := logger.NewLogger(&cfg.Logger)
	if err != nil {
		startupLog.Fatal("failed to create logger", zap.Error(err))
	}
	defer zapLog.Sync()

	db, err := repository.NewDB(&cfg.DB)
	if err != nil {
		zapLog.Fatal("failed to connect database", zap.Error(err))
	}
	defer db.Close()

	orderRepo := repository.NewOrderRepository(db)
	resultRepo := repository.NewTranscriptionResultRepository(db)
	summaryRepo := repository.NewMeetingSummaryRepository(db)

	s3Service := service.NewS3Service(cfg, zapLog)
	asrService := service.NewASRService(&cfg.ASR, zapLog)
	llmService := service.NewLLMService(&cfg.LLM, zapLog)
	audioService := service.NewAudioService(zapLog)
	orderService := service.NewOrderService(orderRepo, asrService, zapLog)
	resultService := service.NewTranscriptionResultService(resultRepo)
	subtitleService := service.NewSubtitleService(s3Service, resultRepo, zapLog)
	meetingNoteService := service.NewMeetingNoteService(llmService, s3Service, summaryRepo, resultRepo, zapLog)

	asrWorker := service.NewASRWorker(orderService, asrService, s3Service, zapLog)
	workerContext, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		asrWorker.Start(workerContext)
	}()

	orderHandler := handler.NewOrderHandler(orderService, resultService, audioService, s3Service, subtitleService, meetingNoteService, zapLog)

	router := setupRouter(zapLog, orderHandler, web.New(account.NewStore(db), orderRepo, zapLog, cfg.Server.SecureCookie))

	addr := listen
	if addr == "" {
		addr = fmt.Sprintf(":%s", cfg.Server.Port)
	}
	srv := &http.Server{Addr: addr, Handler: router}

	go func() {
		zapLog.Info("server started", zap.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zapLog.Fatal("server failed", zap.Error(err))
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	stopWorker()

	zapLog.Info("server shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		zapLog.Fatal("server shutdown failed", zap.Error(err))
	}

	select {
	case <-workerDone:
	case <-ctx.Done():
	}
	zapLog.Info("server stopped")
}

func setupRouter(
	zapLog *zap.Logger,
	orderHandler *handler.OrderHandler,
	webRoutes *web.Routes,
) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	origin := http.NewCrossOriginProtection()
	router.Use(func(c *gin.Context) {
		if origin.Check(c.Request) != nil {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	})
	router.Use(middleware.LoggerMiddleware(zapLog))

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	webRoutes.Register(router)
	private := router.Group("/", webRoutes.RequireSession)
	webRoutes.RegisterPrivate(private)
	private.POST("/orders", orderHandler.CreateOrder)
	private.POST("/orders/stream", orderHandler.CreateOrderStream)
	private.GET("/orders/:order_no", webRoutes.RequireOrder, orderHandler.GetOrder)
	private.GET("/orders", orderHandler.ListOrders)
	private.DELETE("/orders/:order_no", webRoutes.RequireOrder, orderHandler.CancelOrder)
	private.GET("/results/:order_no", webRoutes.RequireOrder, orderHandler.GetResult)
	private.POST("/subtitles/:order_no", webRoutes.RequireOrder, orderHandler.GenerateSubtitle)
	private.GET("/subtitles/:order_no", webRoutes.RequireOrder, orderHandler.GetSubtitle)
	private.POST("/meeting_notes/:order_no", webRoutes.RequireOrder, orderHandler.GenerateMeetingNote)
	private.GET("/meeting_notes/:order_no", webRoutes.RequireOrder, orderHandler.GetMeetingNote)

	return router
}
