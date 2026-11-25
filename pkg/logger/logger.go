package logger

import (
	"fmt"
	"os"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"

	"vrec/internal/config"
)

func NewStartupLogger() *zap.Logger {
	return zap.New(zapcore.NewCore(newEncoder("json"), zapcore.Lock(os.Stderr), zapcore.ErrorLevel))
}

func NewLogger(cfg *config.LoggerConfig) (*zap.Logger, error) {
	level, err := zapcore.ParseLevel(cfg.Level)
	if err != nil {
		return nil, fmt.Errorf("logger.level: %w", err)
	}
	if cfg.Format != "" && cfg.Format != "json" && cfg.Format != "console" {
		return nil, fmt.Errorf("unsupported logger.format %q", cfg.Format)
	}

	stderrLevel := level
	if cfg.Path != "" {
		stderrLevel = max(level, zapcore.WarnLevel)
	}
	stderr := zapcore.NewCore(newEncoder(cfg.Format), zapcore.Lock(os.Stderr), stderrLevel)
	if cfg.Path == "" {
		return zap.New(stderr), nil
	}

	file := &lumberjack.Logger{
		Filename:   cfg.Path,
		MaxSize:    cfg.MaxSize,
		MaxBackups: cfg.MaxBackups,
		MaxAge:     cfg.MaxAge,
		Compress:   cfg.Compress,
	}
	rotating := zapcore.NewCore(newEncoder(cfg.Format), zapcore.AddSync(file), level)
	return zap.New(zapcore.NewTee(stderr, rotating)), nil
}

func newEncoder(format string) zapcore.Encoder {
	cfg := zap.NewProductionEncoderConfig()
	cfg.TimeKey = "ts"
	cfg.EncodeTime = zapcore.ISO8601TimeEncoder
	if format == "console" {
		return zapcore.NewConsoleEncoder(cfg)
	}
	return zapcore.NewJSONEncoder(cfg)
}
