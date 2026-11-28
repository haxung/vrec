package handler

import (
	"context"
	stderrors "errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/middleware"
	"vrec/internal/service"
	"vrec/internal/web"
	"vrec/pkg/errors"
	"vrec/pkg/response"
)

func (h *OrderHandler) BeginDirectUpload(c *gin.Context) {
	var req struct {
		Filename string `json:"filename"`
		Size     int64  `json:"size"`
	}
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "无法读取上传文件信息。")
		return
	}

	filename := filepath.Base(strings.ReplaceAll(req.Filename, "\\", "/"))
	if len(filename) > 180 || filename == "." || filename == ".." || filename == "/" ||
		strings.IndexFunc(filename, unicode.IsControl) >= 0 || req.Size <= 0 {
		response.Error(c, errors.ErrInvalidParams.Code, "文件名无效或文件为空。")
		return
	}
	if req.Size > service.MaxAudioSizeBytes {
		response.Error(c, errors.ErrAudioTooLarge.Code, "录音大小超过 1 GiB。")
		return
	}

	ticket, err := h.orderService.BeginDirectUpload(c.Request.Context(), h.s3Service, web.UserID(c), filename, req.Size)
	if err != nil {
		h.logger.Error("prepare direct upload", zap.String("request_id", c.Writer.Header().Get(middleware.RequestIDHeader)), zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, "无法申请上传，请稍后重试。")
		return
	}
	response.Success(c, ticket)
}

func (h *OrderHandler) CompleteDirectUpload(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := uuid.Parse(c.Param("upload_id"))
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "上传编号无效。")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	order, err := h.orderService.CompleteDirectUpload(ctx, h.s3Service, h.audioService, web.UserID(c), id)
	switch {
	case err == nil:
		writeOrderAccepted(c, order)
	case stderrors.Is(err, service.ErrDirectUploadUnavailable):
		response.ErrorWithStatus(c, http.StatusGone, errors.ErrInvalidParams.Code, "上传已过期或不存在，请重新上传。")
	case stderrors.Is(err, service.ErrDirectUploadNotReady):
		response.ErrorWithStatus(c, http.StatusConflict, errors.ErrInvalidParams.Code, "存储中的文件缺失或大小不符，请重新上传。")
	case stderrors.Is(err, service.ErrDirectUploadAudio):
		h.logger.Warn("direct upload failed audio validation", zap.String("upload_id", id.String()), zap.Error(err))
		response.ErrorWithStatus(c, http.StatusUnprocessableEntity, errors.ErrInvalidParams.Code, "音频无效或超出时长限制，请选择其他文件。")
	default:
		h.logger.Error("complete direct upload", zap.String("request_id", c.Writer.Header().Get(middleware.RequestIDHeader)),
			zap.String("upload_id", id.String()), zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, "暂时无法确认上传，请再次点击提交。")
	}
}
