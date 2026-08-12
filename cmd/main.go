package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/handler"
	"vrec/internal/middleware"
	"vrec/internal/repository"
	"vrec/internal/service"
	"vrec/pkg/logger"
)

var (
	path = "config.toml"
)

func parseCommand() {
	flag.StringVar(&path, "path", path, "server config path")
	flag.Parse()
}

func main() {
	parseCommand()

	// 加载配置
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	// 初始化日志
	zapLog, err := logger.NewLogger(&cfg.Logger)
	if err != nil {
		log.Fatalf("failed to create logger: %v", err)
	}
	defer zapLog.Sync()

	// 初始化数据库
	db, err := repository.NewDB(&cfg.DB)
	if err != nil {
		zapLog.Fatal("failed to connect database", zap.Error(err))
	}
	defer db.Close()

	// 初始化 Repository
	orderRepo := repository.NewOrderRepository(db)
	resultRepo := repository.NewTranscriptionResultRepository(db)
	summaryRepo := repository.NewMeetingSummaryRepository(db)

	// 初始化 Service
	s3Service := service.NewS3Service(cfg, zapLog)
	asrService := service.NewASRService(&cfg.ASR, zapLog)
	llmService := service.NewLLMService(&cfg.LLM, zapLog)
	audioService := service.NewAudioService(cfg, zapLog)
	orderService := service.NewOrderService(cfg, orderRepo, resultRepo, s3Service, asrService, zapLog)
	resultService := service.NewTranscriptionResultService(resultRepo, zapLog)
	subtitleService := service.NewSubtitleService(cfg, s3Service, resultRepo, zapLog)
	meetingNoteService := service.NewMeetingNoteService(cfg, llmService, s3Service, summaryRepo, resultRepo, zapLog)

	// 启动 ASR 轮询 worker
	asrWorker := service.NewASRWorker(orderService, asrService, s3Service, cfg, zapLog)
	go asrWorker.Start()

	// 初始化 Handler
	orderHandler := handler.NewOrderHandler(orderService, resultService, audioService, s3Service, asrService, subtitleService, meetingNoteService, zapLog)

	// 启动服务器
	router := setupRouter(zapLog, orderHandler)

	addr := fmt.Sprintf(":%s", cfg.Server.Port)
	srv := &http.Server{Addr: addr, Handler: router}

	go func() {
		zapLog.Info("server started", zap.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zapLog.Fatal("server failed", zap.Error(err))
		}
	}()

	// 等待信号
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	zapLog.Info("server shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		zapLog.Fatal("server shutdown failed", zap.Error(err))
	}

	zapLog.Info("server stopped")
}

func setupRouter(
	zapLog *zap.Logger,
	orderHandler *handler.OrderHandler,
) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))
	router.Use(middleware.LoggerMiddleware(zapLog))

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	router.POST("/orders", orderHandler.CreateOrder)
	router.POST("/orders/stream", orderHandler.CreateOrderStream)
	router.GET("/orders/:order_no", orderHandler.GetOrder)
	router.GET("/orders", orderHandler.ListOrders)
	router.DELETE("/orders/:order_no", orderHandler.CancelOrder)
	router.GET("/results/:order_no", orderHandler.GetResult)
	router.POST("/subtitles/:order_no", orderHandler.GenerateSubtitle)
	router.GET("/subtitles/:order_no", orderHandler.GetSubtitle)
	router.POST("/meeting_notes/:order_no", orderHandler.GenerateMeetingNote)
	router.GET("/meeting_notes/:order_no", orderHandler.GetMeetingNote)

	return router
}
