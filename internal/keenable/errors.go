package keenable

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type ErrorKind string

const (
	ErrorKindInvalidRequest      ErrorKind = "invalid_request"
	ErrorKindInsufficientCredits ErrorKind = "insufficient_credits"
	ErrorKindRateLimited         ErrorKind = "rate_limited"
	ErrorKindUnauthorized        ErrorKind = "unauthorized"
	ErrorKindForbidden           ErrorKind = "forbidden"
	ErrorKindTargetBlocked       ErrorKind = "target_blocked"
	ErrorKindServerError         ErrorKind = "server_error"
	ErrorKindNetworkError        ErrorKind = "network_error"
	ErrorKindInvalidResponse     ErrorKind = "invalid_response"
)

type APIError struct {
	Kind       ErrorKind
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
	Err        error
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	parts := []string{"keenable api error"}
	if e.Kind != "" {
		parts = append(parts, "kind="+string(e.Kind))
	}
	if e.StatusCode > 0 {
		parts = append(parts, fmt.Sprintf("status=%d", e.StatusCode))
	}
	if strings.TrimSpace(e.Code) != "" {
		parts = append(parts, "code="+strings.TrimSpace(e.Code))
	}
	if strings.TrimSpace(e.Message) != "" {
		parts = append(parts, strings.TrimSpace(e.Message))
	}
	return strings.Join(parts, ": ")
}

func (e *APIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *APIError) IsInsufficientCredits() bool {
	return e != nil && e.Kind == ErrorKindInsufficientCredits
}

func (e *APIError) IsRateLimited() bool {
	return e != nil && e.Kind == ErrorKindRateLimited
}

func (e *APIError) IsUnauthorized() bool {
	return e != nil && e.Kind == ErrorKindUnauthorized
}

func (e *APIError) IsForbidden() bool {
	return e != nil && e.Kind == ErrorKindForbidden
}

func (e *APIError) IsTargetBlocked() bool {
	return e != nil && e.Kind == ErrorKindTargetBlocked
}

func (e *APIError) IsServerError() bool {
	return e != nil && e.Kind == ErrorKindServerError
}

func (e *APIError) IsNetworkError() bool {
	return e != nil && e.Kind == ErrorKindNetworkError
}

func IsInsufficientCredits(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsInsufficientCredits()
}

func IsRateLimited(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsRateLimited()
}

func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsUnauthorized()
}

func IsForbidden(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsForbidden()
}

func IsTargetBlocked(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsTargetBlocked()
}

func IsServerError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsServerError()
}

func IsNetworkError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsNetworkError()
}
