package response

import (
	"net/http"

	"vrec/pkg/errors"

	"github.com/gin-gonic/gin"
)

type Response struct {
	Code errors.ErrorCode `json:"code"`
	Msg  string           `json:"msg"`
	Data any              `json:"data,omitempty"`
}

func Success(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Response{
		Code: 0,
		Msg:  "success",
		Data: data,
	})
}

func Error(c *gin.Context, code errors.ErrorCode, msg string) {
	c.JSON(http.StatusOK, Response{
		Code: code,
		Msg:  msg,
	})
}

func ErrorWithStatus(c *gin.Context, httpStatus int, code errors.ErrorCode, msg string) {
	c.JSON(httpStatus, Response{
		Code: code,
		Msg:  msg,
	})
}

func ErrorWithData(c *gin.Context, code errors.ErrorCode, msg string, data interface{}) {
	c.JSON(http.StatusOK, Response{
		Code: code,
		Msg:  msg,
		Data: data,
	})
}
