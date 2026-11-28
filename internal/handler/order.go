package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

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
