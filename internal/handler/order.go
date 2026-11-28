package handler

import (
	"encoding/json"
	stderrors "errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vrec/internal/middleware"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/service"
	"vrec/internal/web"
	"vrec/pkg/errors"
	"vrec/pkg/response"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type OrderHandler struct {
	orderService    *service.OrderService
	resultService   *service.TranscriptionResultService
	audioService    *service.AudioService
	s3Service       *service.S3Service
	subtitleService *service.SubtitleService
	meetingService  *service.MeetingNoteService
	logger          *zap.Logger
}

func NewOrderHandler(orderService *service.OrderService, resultService *service.TranscriptionResultService, audioService *service.AudioService, s3Service *service.S3Service, subtitleService *service.SubtitleService, meetingService *service.MeetingNoteService, logger *zap.Logger) *OrderHandler {
	return &OrderHandler{
		orderService:    orderService,
		resultService:   resultService,
		audioService:    audioService,
		s3Service:       s3Service,
		subtitleService: subtitleService,
		meetingService:  meetingService,
		logger:          logger,
	}
}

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

	s3Key := h.s3Service.GenerateKeyWithFilename("audio", header.Filename)
	contentType := mime.TypeByExtension(filepath.Ext(header.Filename))
	uploadResult, err := h.s3Service.Upload(c.Request.Context(), s3Key, file, audioInfo.Size, contentType)
	if err != nil {
		uploadLog.Error("audio upload to S3 failed", zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, "failed to upload to s3")
		return
	}

	a, _ := strconv.ParseBool(c.Request.FormValue("need_subtitle"))
	b, _ := strconv.ParseBool(c.Request.FormValue("need_meeting_note"))
	callbackURL := c.Request.FormValue("callback_url")
	order, err := h.orderService.CreateOrder(c.Request.Context(), web.UserID(c), uploadResult.URL, model.OrderSourceStream, audioInfo, a, b, callbackURL, uploadResult)
	if err != nil {
		uploadLog.Error("create order failed", zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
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

	filename := extractFilenameFromURL(req.AudioURL)
	s3Key := h.s3Service.GenerateKeyWithFilename("audio", filename)
	contentType := mime.TypeByExtension(filepath.Ext(filename))
	uploadResult, err := h.s3Service.Upload(c.Request.Context(), s3Key, reader, audioInfo.Size, contentType)
	if err != nil {
		response.Error(c, errors.ErrInternalError.Code, "failed to upload to s3")
		return
	}

	order, err := h.orderService.CreateOrder(c.Request.Context(), web.UserID(c), req.AudioURL, model.OrderSourceRemote, audioInfo, req.NeedSubtitle, req.NeedMeetingNote, req.CallbackURL, uploadResult)
	if err != nil {
		h.logger.Error("create order failed", zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	writeOrderAccepted(c, order)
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

type GetOrderReq struct {
	OrderNo string `uri:"order_no" binding:"required"`
}

func (h *OrderHandler) GetOrder(c *gin.Context) {
	var req GetOrderReq
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid parameters: "+err.Error())
		return
	}

	orderNo, err := uuid.Parse(req.OrderNo)
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid order_no format")
		return
	}

	order, err := h.orderService.GetByOrderNo(c.Request.Context(), orderNo)
	if err != nil {
		if errors.Is(err, errors.ErrOrderNotFound) {
			response.Error(c, errors.ErrOrderNotFound.Code, errors.ErrOrderNotFound.Msg)
			return
		}
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	s3Expired := h.orderService.IsS3URLExpired(order)
	response.Success(c, gin.H{
		"order_no":       order.OrderNo.String(),
		"status":         order.Status,
		"original_url":   order.OriginalURL,
		"audio_duration": order.AudioDuration,
		"audio_format":   order.AudioFormat,
		"sample_rate":    order.SampleRate,
		"channels":       order.Channels,
		"bit_rate":       order.BitRate,
		"codec":          order.Codec,
		"s3_url":         order.S3URL,
		"s3_expired":     s3Expired,
		"created_at":     order.CreatedAt,
	})
}

type ListOrdersReq struct {
	Limit        int    `form:"limit" binding:"omitempty,min=1,max=100"`
	Page         *int   `form:"page" binding:"omitempty,min=1"`
	Search       string `form:"q" binding:"max=200"`
	AfterOrderNo string `form:"after_order_no" binding:"omitempty"`
	AfterTime    string `form:"after_time" binding:"omitempty"` // RFC3339 format
}

func (h *OrderHandler) ListOrders(c *gin.Context) {
	var req ListOrdersReq
	if err := c.ShouldBindQuery(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid parameters")
		return
	}

	limit := 20
	if req.Limit != 0 {
		limit = req.Limit
	}
	if search := strings.TrimSpace(req.Search); req.Page != nil || search != "" {
		page := 1
		if req.Page != nil {
			page = *req.Page
		}
		result, err := h.orderService.GetUserOrderPage(c.Request.Context(), web.UserID(c), page, limit, search)
		if err != nil {
			response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
			return
		}
		response.Success(c, result)
		return
	}
	afterOrderNo := req.AfterOrderNo
	var afterCreatedAt time.Time
	if req.AfterTime != "" {
		afterCreatedAt, _ = time.Parse(time.RFC3339, req.AfterTime)
	}

	orders, err := h.orderService.GetUserOrders(c.Request.Context(), web.UserID(c), limit, afterOrderNo, afterCreatedAt)
	if err != nil {
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	response.Success(c, gin.H{
		"orders": orders,
	})
}

type GetResultReq struct {
	OrderNo string `uri:"order_no" binding:"required"`
}

func (h *OrderHandler) GetResult(c *gin.Context) {
	var req GetResultReq
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid parameters")
		return
	}

	orderNo, err := uuid.Parse(req.OrderNo)
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid order_no format")
		return
	}

	result, err := h.resultService.GetByOrderNo(c.Request.Context(), orderNo)
	if err != nil {
		if errors.Is(err, errors.ErrResultNotFound) {
			response.Error(c, errors.ErrResultNotFound.Code, errors.ErrResultNotFound.Msg)
			return
		}
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	resultText := result.ResultText
	if resultText == "" && result.ResultS3Key != "" {
		data, err := h.s3Service.Download(c.Request.Context(), result.ResultS3Key)
		if err == nil && len(data) > 0 {
			resultText = string(data)
		}
	}

	var asrResult model.TranscriptionResponse
	if err := json.Unmarshal([]byte(resultText), &asrResult); err != nil {
		response.Success(c, gin.H{
			"order_no":    result.OrderNo.String(),
			"result_text": resultText,
		})
		return
	}

	response.Success(c, gin.H{
		"order_no":    result.OrderNo.String(),
		"file_url":    asrResult.FileURL,
		"properties":  asrResult.Properties,
		"transcripts": asrResult.Transcripts,
	})
}

type CancelOrderReq struct {
	OrderNo string `uri:"order_no" binding:"required"`
}

func (h *OrderHandler) CancelOrder(c *gin.Context) {
	var req CancelOrderReq
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid parameters")
		return
	}

	orderNo, err := uuid.Parse(req.OrderNo)
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid order_no format")
		return
	}

	order, err := h.orderService.GetByOrderNo(c.Request.Context(), orderNo)
	if err != nil {
		if errors.Is(err, errors.ErrOrderNotFound) {
			response.Error(c, errors.ErrOrderNotFound.Code, errors.ErrOrderNotFound.Msg)
			return
		}
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	if err := h.orderService.CancelOrder(c.Request.Context(), orderNo, order.TaskID); err != nil {
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}

	response.Success(c, nil)
}

func (h *OrderHandler) GenerateSubtitle(c *gin.Context) {
	h.enqueueArtifact(c, repository.ArtifactSubtitles)
}

func (h *OrderHandler) GenerateMeetingNote(c *gin.Context) {
	h.enqueueArtifact(c, repository.ArtifactMeetingNotes)
}

func (h *OrderHandler) enqueueArtifact(c *gin.Context, kind repository.ArtifactKind) {
	orderNo, err := uuid.Parse(c.Param("order_no"))
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid order_no format")
		return
	}
	if kind == repository.ArtifactMeetingNotes && !h.meetingService.IsLLMEnabled() {
		response.Error(c, errors.ErrLLMNotEnabled.Code, errors.ErrLLMNotEnabled.Msg)
		return
	}
	status, err := h.orderService.EnqueueArtifact(c.Request.Context(), orderNo, kind)
	if err != nil {
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}
	if status == "" {
		response.Error(c, errors.ErrOrderStatusInvalid.Code, "order not succeeded yet")
		return
	}
	if status == repository.ArtifactSuccess {
		h.getArtifact(c, kind)
		return
	}
	c.JSON(http.StatusAccepted, response.Response{Msg: "accepted", Data: artifactState(orderNo, status)})
}

func (h *OrderHandler) GetSubtitle(c *gin.Context) {
	h.getArtifact(c, repository.ArtifactSubtitles)
}

func (h *OrderHandler) GetMeetingNote(c *gin.Context) {
	h.getArtifact(c, repository.ArtifactMeetingNotes)
}

func (h *OrderHandler) getArtifact(c *gin.Context, kind repository.ArtifactKind) {
	orderNo, err := uuid.Parse(c.Param("order_no"))
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "invalid order_no format")
		return
	}
	ctx := c.Request.Context()
	status, err := h.orderService.ArtifactStatus(ctx, orderNo, kind)
	if err != nil {
		response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
		return
	}
	if status != "" && status != repository.ArtifactSuccess {
		response.Success(c, artifactState(orderNo, status))
		return
	}

	data := artifactState(orderNo, repository.ArtifactSuccess)
	switch kind {
	case repository.ArtifactSubtitles:
		content, err := h.subtitleService.GetSubtitleContent(ctx, orderNo)
		if err != nil {
			if errors.Is(err, errors.ErrSubtitleNotFound) {
				response.Success(c, artifactState(orderNo, "idle"))
			} else {
				response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
			}
			return
		}
		data["subtitle_content"] = content
	case repository.ArtifactMeetingNotes:
		content, err := h.meetingService.GetMeetingNoteContent(ctx, orderNo)
		if err != nil {
			if errors.Is(err, errors.ErrMeetingNoteNotFound) {
				response.Success(c, artifactState(orderNo, "idle"))
			} else {
				response.Error(c, errors.ErrInternalError.Code, errors.ErrInternalError.Msg)
			}
			return
		}
		data["summary_text"] = content
	}
	response.Success(c, data)
}

func artifactState(orderNo uuid.UUID, status repository.ArtifactStatus) gin.H {
	return gin.H{"order_no": orderNo.String(), "status": status}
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
