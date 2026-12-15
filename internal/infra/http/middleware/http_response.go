package middleware

import (
	"encoding/json"
	"net/http"
)

const (
	rateLimitExceededMessage  = "you have reached the maximum number of requests or actions allowed within a certain time frame"
	serviceUnavailableMessage = "service temporarily unavailable"
)

func writeRateLimitExceeded(w http.ResponseWriter) {
	writeJSONError(w, http.StatusTooManyRequests, rateLimitExceededMessage)
}

func writeServiceUnavailable(w http.ResponseWriter) {
	writeJSONError(w, http.StatusServiceUnavailable, serviceUnavailableMessage)
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)

	resp := map[string]string{
		"error": message,
	}

	if err := json.NewEncoder(w).Encode(resp); err != nil {
		return
	}
}
