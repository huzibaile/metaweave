package httpapi

import (
	"encoding/json"
	"net/http"
)

// RespondJSON 以给定状态码写出 JSON 响应。
func RespondJSON(w http.ResponseWriter, status int, response any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if response != nil {
		_ = json.NewEncoder(w).Encode(response)
	}
}

func writeJSON(w http.ResponseWriter, status int, response any) {
	RespondJSON(w, status, response)
}

type statusResponse struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
