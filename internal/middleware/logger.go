package middleware

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const RequestIDHeader = "X-Request-ID"

func LoggerMiddleware(logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		query := c.Request.URL.RawQuery
		if path == "/orders" && c.Request.URL.Query().Has("q") {
			params := c.Request.URL.Query()
			params.Del("q")
			query = params.Encode()
		}
		requestLog := logger
		upload := c.Request.Method == http.MethodPost && path == "/orders/stream"
		if upload {
			requestID := uuid.NewString()
			c.Header(RequestIDHeader, requestID)
			requestLog = logger.With(zap.String("request_id", requestID))
			requestLog.Info("audio upload started", zap.Int64("content_length", c.Request.ContentLength))
		}

		c.Next()

		latency := time.Since(start)
		if query != "" {
			path = path + "?" + query
		}

		level := zap.InfoLevel
		if upload && c.Writer.Status() >= http.StatusBadRequest {
			level = zap.WarnLevel
		}
		requestLog.Log(level, "http request",
			zap.Int("status", c.Writer.Status()),
			zap.String("method", c.Request.Method),
			zap.String("path", path),
			zap.String("ip", c.ClientIP()),
			zap.Duration("latency", latency),
		)
	}
}
