package arc

import (
	"fmt"
	"net/http"
)

// StatusError signals an explicit HTTP error response from a loader (for example
// 404 Not Found or 403 Forbidden) that renders inside the client's ErrorBoundary.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("http %d %s", e.Status, http.StatusText(e.Status))
}

// Error creates a StatusError with the given HTTP status code and user-facing message.
// Status codes outside 400-599 default to 500 Internal Server Error.
func Error(status int, message string) error {
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return &StatusError{Status: status, Message: message}
}

// NotFound returns a 404 StatusError with a user-facing message.
func NotFound(message string) error {
	return Error(http.StatusNotFound, message)
}

// Forbidden returns a 403 StatusError with a user-facing message.
func Forbidden(message string) error {
	return Error(http.StatusForbidden, message)
}

// Unauthorized returns a 401 StatusError with a user-facing message.
func Unauthorized(message string) error {
	return Error(http.StatusUnauthorized, message)
}
