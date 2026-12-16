package handler

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

type errorResponse struct {
	Error string `json:"error"`
}

// responseHandler encodes JSON HTTP responses consistently across handlers.
type responseHandler struct {
	logger *slog.Logger
}

func newResponseHandler(logger *slog.Logger) *responseHandler {
	if logger == nil {
		logger = slog.Default()
	}

	return &responseHandler{logger: logger}
}

func (h *responseHandler) writeJSON(w http.ResponseWriter, r *http.Request, body any, statusCode int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(statusCode)

	if err := json.NewEncoder(w).Encode(body); err != nil {
		h.logger.ErrorContext(r.Context(), "failed to encode json response", "error", err)
	}
}

func (h *responseHandler) writeError(w http.ResponseWriter, r *http.Request, message string, statusCode int) {
	h.writeJSON(w, r, errorResponse{Error: message}, statusCode)
}

func (h *responseHandler) writeDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		h.writeError(w, r, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	h.writeError(w, r, "invalid request body", http.StatusBadRequest)
}
