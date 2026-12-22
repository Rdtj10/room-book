package model

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound        = errors.New("resource not found")
	ErrConflict        = errors.New("resource conflict")
	ErrForbidden       = errors.New("forbidden")
	ErrUnauthorized    = errors.New("unauthorized")
	ErrValidation      = errors.New("validation failed")
	ErrRoomUnavailable = errors.New("room unavailable")
)

// AppError represents a domain error safe to serialize to API clients.
type AppError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
	Err     error  `json:"-"`
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s (%v)", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error {
	return e.Err
}

func NewAppError(sentinel error, code, message string) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Err:     sentinel,
	}
}

func NewAppErrorWithDetails(sentinel error, code, message string, details any) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Details: details,
		Err:     sentinel,
	}
}
