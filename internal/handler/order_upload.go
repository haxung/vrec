package handler

import (
	stderrors "errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"vrec/internal/middleware"
	"vrec/internal/model"
	"vrec/internal/service"
	"vrec/internal/web"
	"vrec/pkg/errors"
	"vrec/pkg/response"
)

type CreateOrderReq struct {
	AudioURL        string `json:"audio_url" binding:"required"`
	NeedSubtitle    bool   `json:"need_subtitle"`
	NeedMeetingNote bool   `json:"need_meeting_note"`
	CallbackURL     string `json:"callback_url"`
}

func (h *OrderHandler) CreateOrderStream(c *gin.Context) {
	const multipartOverhead = 10 << 20
	ctx := c.Request.Context()
	uploadLog := h.logger.With(zap.String("request_id", c.Writer.Header().Get(middleware.RequestIDHeader)))
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.MaxAudioSizeBytes+multipartOverhead)
	if err := c.Request.ParseMultipartForm(0); err != nil {
		uploadLog.Warn("audio upload body could not be read", zap.Error(err))
		var limit *http.MaxBytesError
		if stderrors.As(err, &limit) {
			response.Error(c, errors.ErrAudioTooLarge.Code, errors.ErrAudioTooLarge.Msg)
		} else {
			response.Error(c, errors.ErrInvalidParams.Code, "invalid multipart upload")
		}
		return
	}
	defer c.Request.MultipartForm.RemoveAll()

	file, header, err := c.Request.FormFile("audio")
	if err != nil {
		uploadLog.Warn("audio upload file could not be opened", zap.Error(err))
		response.Error(c, errors.ErrInvalidParams.Code, "missing audio file")
		return
	}
	defer file.Close()
	uploadLog = uploadLog.With(zap.Int64("audio_bytes", header.Size))

	if header.Size > service.MaxAudioSizeBytes {
		uploadLog.Warn("audio upload exceeds size limit")
		response.Error(c, errors.ErrAudioTooLarge.Code, errors.ErrAudioTooLarge.Msg)
		return
	}
	var audioInfo *service.AudioInfo
	if diskFile, ok := file.(*os.File); ok {
		audioInfo, err = h.audioService.ProbeFile(ctx, diskFile.Name())
	} else {
		// A shared multipart temp file may contain other parts.
		audioInfo, err = h.audioService.ParseFromReader(ctx, file, header.Filename)
	}
	if err != nil {
		uploadLog.Warn("audio upload probe failed", zap.Error(err))
		response.Error(c, errors.ErrInvalidParams.Code, "failed to parse audio")
		return
	}

	if !h.validateAudio(c, audioInfo) {
		uploadLog.Warn("audio upload failed validation", zap.Int64("duration_seconds", audioInfo.Duration))
		return
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		uploadLog.Error("audio upload could not be rewound", zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, "failed to rewind audio")
		return
	}

	needSubtitle, _ := strconv.ParseBool(c.Request.FormValue("need_subtitle"))
	needMeetingNote, _ := strconv.ParseBool(c.Request.FormValue("need_meeting_note"))
	order, err := h.orderService.UploadAndCreateOrder(ctx, h.s3Service, file, service.OrderUpload{
		OwnerID: web.UserID(c), Filename: header.Filename, Source: model.OrderSourceStream,
		Audio: audioInfo, NeedSubtitle: needSubtitle, NeedMeetingNote: needMeetingNote,
		CallbackURL: c.Request.FormValue("callback_url"),
	})
	if err != nil {
		writeOrderUploadError(c, uploadLog, err)
		return
	}

	writeOrderAccepted(c, order)
}

func (h *OrderHandler) CreateOrder(c *gin.Context) {
	var req CreateOrderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid parameters: "+err.Error())
		return
	}

	audioInfo, reader, err := h.audioService.ParseFromURL(c.Request.Context(), req.AudioURL)
	if stderrors.Is(err, service.ErrAudioSizeLimit) {
		response.Error(c, errors.ErrAudioTooLarge.Code, errors.ErrAudioTooLarge.Msg)
		return
	}
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "failed to parse audio from url")
		return
	}

	defer reader.Close()

	if !h.validateAudio(c, audioInfo) {
		return
	}

	order, err := h.orderService.UploadAndCreateOrder(c.Request.Context(), h.s3Service, reader, service.OrderUpload{
		OwnerID: web.UserID(c), Filename: extractFilenameFromURL(req.AudioURL),
		OriginalURL: req.AudioURL, Source: model.OrderSourceRemote, Audio: audioInfo,
		NeedSubtitle: req.NeedSubtitle, NeedMeetingNote: req.NeedMeetingNote, CallbackURL: req.CallbackURL,
	})
	if err != nil {
		writeOrderUploadError(c, h.logger, err)
		return
	}

	writeOrderAccepted(c, order)
}

func writeOrderUploadError(c *gin.Context, log *zap.Logger, err error) {
	log.Error("failed to create uploaded order", zap.Error(err))
	message := errors.ErrInternalError.Msg
	if stderrors.Is(err, service.ErrOrderAudioUpload) {
		message = "failed to upload to s3"
	}
	response.Error(c, errors.ErrInternalError.Code, message)
}

func (h *OrderHandler) validateAudio(c *gin.Context, audioInfo *service.AudioInfo) bool {
	if err := h.audioService.ValidateAudio(audioInfo); err != nil {
		if strings.Contains(err.Error(), "size") {
			response.Error(c, errors.ErrAudioTooLarge.Code, errors.ErrAudioTooLarge.Msg)
			return false
		}
		if strings.Contains(err.Error(), "duration") {
			response.Error(c, errors.ErrAudioTooLong.Code, errors.ErrAudioTooLong.Msg)
			return false
		}
		response.Error(c, errors.ErrInvalidParams.Code, err.Error())
		return false
	}
	return true
}

func writeOrderAccepted(c *gin.Context, order *model.Order) {
	response.Success(c, gin.H{
		"order_no":       order.OrderNo.String(),
		"status":         order.Status,
		"audio_duration": order.AudioDuration,
	})
}

func extractFilenameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "audio.mp3" // 默认文件名
	}
	filename := filepath.Base(u.Path)
	if filename == "" || filename == "." || filename == "/" {
		return "audio.mp3"
	}
	return filename
}
