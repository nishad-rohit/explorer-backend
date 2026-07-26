package handlers

import (
	"encoding/json"
	"net/http"
)

func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteSuccessJSON formats a standard successful API response
func WriteSuccessJSON[T any](w http.ResponseWriter, httpStatusCode int, message string, data T) {
	if message == "" {
		message = "success" // Default success message
	}
	// We'll use the httpStatusCode for the JSON body code on success
	resp := APIResponse[T]{
		Code:    httpStatusCode,
		Message: message,
		Data:    data,
	}
	WriteJSON(w, httpStatusCode, resp)
}

// WriteErrorJSON now takes a separate appCode for the JSON body
func WriteErrorJSON(w http.ResponseWriter, httpStatusCode int, appCode int, message string) {
	resp := APIResponse[EmptyData]{
		Code:    appCode, // Use the custom appCode
		Message: message,
		Data:    EmptyData{},
	}
	WriteJSON(w, httpStatusCode, resp) // Use the httpStatusCode for the header
}
