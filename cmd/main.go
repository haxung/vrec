package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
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

	orderRepo := repository.NewOrderRepository(db, cfg.DB.ResultCompressionThresholdBytes)
	resultRepo := repository.NewTranscriptionResultRepository(db, cfg.DB.ResultCompressionThresholdBytes)
	summaryRepo := repository.NewMeetingSummaryRepository(db, cfg.DB.ResultCompressionThresholdBytes)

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
	var workers sync.WaitGroup
	workers.Go(func() { asrWorker.Start(workerContext) })
	workers.Go(func() {
		orderService.RunArtifactWorker(workerContext, repository.ArtifactSubtitles, func(ctx context.Context, orderNo uuid.UUID) error {
			_, err := subtitleService.GenerateSubtitle(ctx, orderNo)
			return err
		})
	})
	workers.Go(func() {
		orderService.RunArtifactWorker(workerContext, repository.ArtifactMeetingNotes, func(ctx context.Context, orderNo uuid.UUID) error {
			_, err := meetingNoteService.GenerateMeetingNote(ctx, orderNo)
			return err
		})
	})
	workerDone := make(chan struct{})
	go func() {
		workers.Wait()
		close(workerDone)
	}()

	orderHandler := handler.NewOrderHandler(orderService, resultService, audioService, s3Service, subtitleService, meetingNoteService, zapLog)

	webRoutes := web.New(account.NewStore(db), orderRepo, zapLog, cfg.Server.SecureCookie)
	webRoutes.UploadOrigin = cfg.S3.UploadEndpoint
	router := setupRouter(zapLog, orderHandler, webRoutes)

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
	router.Use(middleware.LoggerMiddleware(zapLog))
	router.Use(gin.Recovery())
	origin := http.NewCrossOriginProtection()
	router.Use(func(c *gin.Context) {
		if origin.Check(c.Request) != nil {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	})

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	webRoutes.Register(router)
	private := router.Group("/", webRoutes.RequireSession)
	webRoutes.RegisterPrivate(private)
	private.POST("/orders", orderHandler.CreateOrder)
	private.POST("/orders/stream", orderHandler.CreateOrderStream)
	private.POST("/uploads", orderHandler.BeginDirectUpload)
	private.POST("/uploads/:upload_id/complete", orderHandler.CompleteDirectUpload)
	private.GET("/orders/:order_no", webRoutes.RequireOrder, orderHandler.GetOrder)
	private.GET("/orders", orderHandler.ListOrders)
	private.DELETE("/orders/:order_no", webRoutes.RequireOrder, orderHandler.CancelOrder)
	private.DELETE("/orders/:order_no/record", webRoutes.RequireOrder, orderHandler.DeleteRecord)
	private.GET("/results/:order_no", webRoutes.RequireOrder, orderHandler.GetResult)
	private.POST("/subtitles/:order_no", webRoutes.RequireOrder, orderHandler.GenerateSubtitle)
	private.GET("/subtitles/:order_no", webRoutes.RequireOrder, orderHandler.GetSubtitle)
	private.POST("/meeting_notes/:order_no", webRoutes.RequireOrder, orderHandler.GenerateMeetingNote)
	private.GET("/meeting_notes/:order_no", webRoutes.RequireOrder, orderHandler.GetMeetingNote)

	return router
}
