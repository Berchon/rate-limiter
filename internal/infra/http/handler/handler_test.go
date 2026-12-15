package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestGetHealthHandler_Handle(t *testing.T) {
	tests := []struct {
		name   string
		logger *slog.Logger
	}{
		{name: "with custom logger", logger: newDiscardLogger()},
		{name: "with nil logger falls back to default", logger: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewGetHealthHandler(tc.logger)
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			rec := httptest.NewRecorder()

			h.Handle(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

			var resp statusResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, "Healthy", resp.Status)
		})
	}
}

func TestGetPingHandler_Handle(t *testing.T) {
	tests := []struct {
		name   string
		logger *slog.Logger
	}{
		{name: "with custom logger", logger: newDiscardLogger()},
		{name: "with nil logger falls back to default", logger: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewGetPingHandler(tc.logger)
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			rec := httptest.NewRecorder()

			h.Handle(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

			var resp statusResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, "Pong", resp.Status)
		})
	}
}

func TestResponseHandler_WriteJSON_EncodeError(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	rh := newResponseHandler(logger)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()

	// Functions cannot be JSON-encoded, triggering the encode error path.
	rh.writeJSON(rec, req, func() {}, http.StatusOK)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, logBuf.String(), "failed to encode json response")
}

func TestResponseHandler_WriteDecodeError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{
			name:       "max bytes error returns 413",
			err:        &http.MaxBytesError{Limit: 1024},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantError:  "request body too large",
		},
		{
			name:       "generic decode error returns 400",
			err:        errors.New("unexpected EOF"),
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid request body",
		},
	}

	rh := newResponseHandler(newDiscardLogger())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/test", nil)
			rec := httptest.NewRecorder()

			rh.writeDecodeError(rec, req, tc.err)

			assert.Equal(t, tc.wantStatus, rec.Code)
			var payload errorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			assert.Equal(t, tc.wantError, payload.Error)
		})
	}
}
