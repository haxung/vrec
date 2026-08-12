package errors

import (
	"fmt"
)

// 错误码枚举
type ErrorCode int

const (
	// 通用错误 (1xxx)
	ErrCodeInternalError ErrorCode = 1001

	// 参数错误 (1xxx)
	ErrCodeInvalidParams ErrorCode = 1002
	ErrCodeAudioTooLarge ErrorCode = 1003
	ErrCodeAudioTooLong  ErrorCode = 1004
	ErrCodeRateLimit     ErrorCode = 1006

	// 订单/业务错误 (5xxx)
	ErrCodeOrderNotFound       ErrorCode = 5001
	ErrCodeOrderStatusInvalid  ErrorCode = 5002
	ErrCodeResultNotFound      ErrorCode = 5003
	ErrCodeSubtitleNotFound    ErrorCode = 5004
	ErrCodeMeetingNoteNotFound ErrorCode = 5005
	ErrCodeLLMNotEnabled       ErrorCode = 5006
)

func (c ErrorCode) String() string {
	switch c {
	case ErrCodeInternalError:
		return "internal error"
	case ErrCodeInvalidParams:
		return "invalid parameters"
	case ErrCodeAudioTooLarge:
		return "audio file exceeds 1GB limit"
	case ErrCodeAudioTooLong:
		return "audio duration exceeds 6 hours limit"
	case ErrCodeRateLimit:
		return "rate limit exceeded"
	case ErrCodeOrderNotFound:
		return "order not found"
	case ErrCodeOrderStatusInvalid:
		return "invalid order status"
	case ErrCodeResultNotFound:
		return "result not found"
	case ErrCodeSubtitleNotFound:
		return "subtitle not found"
	case ErrCodeMeetingNoteNotFound:
		return "meeting note not found"
	case ErrCodeLLMNotEnabled:
		return "llm not enabled"
	default:
		return fmt.Sprintf("unknown error code: %d", c)
	}
}

// 错误定义
type AppError struct {
	Code ErrorCode `json:"code"`
	Msg  string    `json:"msg"`
	Err  error     `json:"-"`
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	return e.Msg
}

func (e *AppError) Unwrap() error {
	return e.Err
}

// 预定义错误实例
var (
	ErrInternalError = &AppError{Code: ErrCodeInternalError, Msg: ErrCodeInternalError.String()}
	ErrInvalidParams = &AppError{Code: ErrCodeInvalidParams, Msg: ErrCodeInvalidParams.String()}
	ErrAudioTooLarge = &AppError{Code: ErrCodeAudioTooLarge, Msg: ErrCodeAudioTooLarge.String()}
	ErrAudioTooLong  = &AppError{Code: ErrCodeAudioTooLong, Msg: ErrCodeAudioTooLong.String()}
	ErrRateLimit     = &AppError{Code: ErrCodeRateLimit, Msg: ErrCodeRateLimit.String()}

	ErrOrderNotFound       = &AppError{Code: ErrCodeOrderNotFound, Msg: ErrCodeOrderNotFound.String()}
	ErrOrderStatusInvalid  = &AppError{Code: ErrCodeOrderStatusInvalid, Msg: ErrCodeOrderStatusInvalid.String()}
	ErrResultNotFound      = &AppError{Code: ErrCodeResultNotFound, Msg: ErrCodeResultNotFound.String()}
	ErrSubtitleNotFound    = &AppError{Code: ErrCodeSubtitleNotFound, Msg: ErrCodeSubtitleNotFound.String()}
	ErrMeetingNoteNotFound = &AppError{Code: ErrCodeMeetingNoteNotFound, Msg: ErrCodeMeetingNoteNotFound.String()}
	ErrLLMNotEnabled       = &AppError{Code: ErrCodeLLMNotEnabled, Msg: ErrCodeLLMNotEnabled.String()}
)

// New 创建新错误
func New(code ErrorCode, msg string) *AppError {
	return &AppError{Code: code, Msg: msg}
}

// Wrap 包装错误
func Wrap(err error, code ErrorCode, msg string) *AppError {
	return &AppError{Code: code, Msg: msg, Err: err}
}

// Is 判断错误是否相同
func Is(err, target error) bool {
	if e, ok := err.(*AppError); ok {
		if t, ok := target.(*AppError); ok {
			return e.Code == t.Code
		}
	}
	return err == target
}
