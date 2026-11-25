package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/web"
	"vrec/pkg/errors"
	"vrec/pkg/response"
)

func (h *OrderHandler) DeleteRecord(c *gin.Context) {
	orderNo, err := uuid.Parse(c.Param("order_no"))
	if err != nil {
		response.Error(c, errors.ErrInvalidParams.Code, "订单号格式无效。")
		return
	}
	deleted, err := h.orderService.DeleteRecord(c.Request.Context(), web.UserID(c), orderNo)
	if err != nil {
		h.logger.Error("failed to delete order record", zap.String("order_no", orderNo.String()), zap.Error(err))
		response.Error(c, errors.ErrInternalError.Code, "删除失败，请重试。")
		return
	}
	if !deleted {
		response.Error(c, errors.ErrInvalidParams.Code, "记录不存在或任务仍在进行。")
		return
	}
	c.Status(http.StatusNoContent)
}
