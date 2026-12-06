package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Common sentinel errors used by handlers.
var (
	ErrNotFound     = errors.New("not found")
	ErrInvalidInput = errors.New("invalid input")
)

// RespondJSON writes a JSON response with the given status.
func RespondJSON(w http.ResponseWriter, status int, response any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if response != nil {
		_ = json.NewEncoder(w).Encode(response)
	}
}

// RespondError maps an error to an HTTP error response.
func RespondError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "operation failed"

	switch {
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
		code = "not_found"
		message = "resource not found"
	case errors.Is(err, ErrInvalidInput):
		status = http.StatusBadRequest
		code = "invalid_input"
		message = "invalid request"
	default:
		if httpErr, ok := err.(*HTTPError); ok { //nolint:errorlint
			status = httpErr.Status
			code = httpErr.Code
			message = httpErr.Message
		}
	}

	RespondJSON(w, status, errorResponse{Code: code, Message: message})
}

// HTTPError is an error carrying an HTTP status and response code.
type HTTPError struct {
	Status  int
	Code    string
	Message string
}

// Error implements the error interface.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func writeJSON(w http.ResponseWriter, status int, response any) {
	RespondJSON(w, status, response)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	RespondJSON(w, status, errorResponse{Code: code, Message: message})
}

type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type statusResponse struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
