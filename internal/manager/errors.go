package manager

import "fmt"

type ErrCode string

const (
	ErrInvalidParam ErrCode = "ERR_INVALID_PARAM"
	ErrNotFound     ErrCode = "ERR_NOT_FOUND"
	ErrRedundantACL ErrCode = "ERR_REDUNDANT_ACL"
	ErrConflict     ErrCode = "ERR_CONFLICT"
	ErrInternal     ErrCode = "ERR_INTERNAL"
)

// AppError carries a machine-readable Code alongside a human Message, so
// the HTTP layer can map it to a status code in one place instead of
// duplicating that logic per handler.
type AppError struct {
	Code    ErrCode
	Message string
}

func (e *AppError) Error() string { return e.Message }

func newErr(code ErrCode, format string, args ...any) *AppError {
	return &AppError{Code: code, Message: fmt.Sprintf(format, args...)}
}
