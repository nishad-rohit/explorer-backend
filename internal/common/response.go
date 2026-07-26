package common

import (
	"errors"
	"fmt"
	"math/big"
)

type APIResponse[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func Success[T any](data T) *APIResponse[T] {
	return &APIResponse[T]{Code: 1, Message: "success", Data: data}
}

func Error[T any](code int, msg string) *APIResponse[T] {
	var zero T
	return &APIResponse[T]{
		Code:    code,
		Message: msg,
		Data:    zero,
	}
}

// AppError defines a standard application error
type AppError struct {
	StatusCode int    // The HTTP status code (e.g., 400, 404, 500)
	Code       int    // The custom application code for the JSON body
	Message    string // The error message for the JSON body
	Err        error  // The original underlying error (optional)
}

// Error implements the error interface
func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("status: %d, code: %d, msg: %s, err: %v", e.StatusCode, e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("status: %d, code: %d, msg: %s", e.StatusCode, e.Code, e.Message)
}

// NewAppError creates a new AppError
func NewAppError(statusCode int, code int, message string) *AppError {
	return &AppError{
		StatusCode: statusCode,
		Code:       code,
		Message:    message,
	}
}

// NewAppErrorWithErr creates a new AppError with an underlying error
func NewAppErrorWithErr(statusCode int, code int, message string, err error) *AppError {
	return &AppError{
		StatusCode: statusCode,
		Code:       code,
		Message:    message,
		Err:        err,
	}
}

func IfNil(x, def *big.Int) *big.Int {
	if x == nil {
		return def
	}
	return x
}
func Err(s string) error { return errors.New(s) }
