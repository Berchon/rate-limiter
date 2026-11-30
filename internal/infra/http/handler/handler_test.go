package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/dto"
	"github.com/Berchon/rate-limiter/internal/business/entity"
	usecasemock "github.com/Berchon/rate-limiter/internal/business/usecase/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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

func TestResponseHandler_RequestResponse_EncodeError(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	rh := NewResponseHandler(logger)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()

	// Functions cannot be JSON-encoded, triggering the encode error path.
	rh.RequestResponse(rec, req, func() {}, http.StatusOK)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, logBuf.String(), "failed to encode json response")
}

func TestCreateAPIKeyHandler_Handle(t *testing.T) {
	type ctxKey string
	const reqIDKey ctxKey = "req_id"

	fixedNow := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	t.Run("creates token successfully with explicit token_ttl and forwards request context", func(t *testing.T) {
		const expectedKey = "sample-key-123"
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		ucMock.EXPECT().
			CreateToken(
				mock.MatchedBy(func(ctx context.Context) bool { return ctx.Value(reqIDKey) == "trace-77" }),
				10, 5, 30, 3600,
			).
			Return(&entity.TokenConfig{
				Token:                  expectedKey,
				TimeWindowSeconds:      10,
				MaxRequests:            5,
				BlockedDurationSeconds: 30,
				TokenTTLSeconds:        3600,
				CreatedAt:              fixedNow,
				ExpiresAt:              fixedNow.Add(3600 * time.Second),
			}, nil).
			Once()

		h := NewCreateAPIKeyHandler(ucMock, newDiscardLogger())
		body := `{"time_window":10,"max_requests":5,"blocked_duration":30,"token_ttl":3600}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), reqIDKey, "trace-77"))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		require.Equal(t, http.StatusCreated, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

		var resp dto.CreateAPIKeyResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, expectedKey, resp.Token)
		assert.Equal(t, 10, resp.TimeWindow)
		assert.Equal(t, 5, resp.MaxRequests)
		assert.Equal(t, 30, resp.BlockedDuration)
		assert.Equal(t, fixedNow.Format(time.RFC3339), resp.CreatedAt)
		assert.Equal(t, fixedNow.Add(3600*time.Second).Format(time.RFC3339), resp.ExpiresAt)
	})

	t.Run("allows optional token_ttl zero and falls back to calculated expiration when ExpiresAt is zero", func(t *testing.T) {
		const expectedKey = "sample-key-default"
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		ucMock.EXPECT().
			CreateToken(mock.Anything, 5, 2, 60, 0).
			Return(&entity.TokenConfig{
				Token:                  expectedKey,
				TimeWindowSeconds:      5,
				MaxRequests:            2,
				BlockedDurationSeconds: 60,
				TokenTTLSeconds:        40,
				CreatedAt:              fixedNow,
			}, nil).
			Once()

		h := NewCreateAPIKeyHandler(ucMock, nil)
		body := `{"time_window":5,"max_requests":2,"blocked_duration":60}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		require.Equal(t, http.StatusCreated, rec.Code)

		var resp dto.CreateAPIKeyResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, expectedKey, resp.Token)
		assert.Equal(t, fixedNow.Add(40*time.Second).Format(time.RFC3339), resp.ExpiresAt)
	})

	t.Run("returns 400 with application/json on malformed request body", func(t *testing.T) {
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		h := NewCreateAPIKeyHandler(ucMock, newDiscardLogger())

		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader("{bad-json}"))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var resp errorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "invalid request body", resp.Error)
	})

	t.Run("returns 413 when request body exceeds max size limit", func(t *testing.T) {
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		h := NewCreateAPIKeyHandler(ucMock, newDiscardLogger())

		oversized := `{"time_window":5,"max_requests":2,"blocked_duration":10,"pad":"` + strings.Repeat("a", maxAPIKeyRequestBodyBytes) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(oversized))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var resp errorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "request body too large", resp.Error)
	})

	t.Run("returns 400 with application/json on invalid rate-limit parameters", func(t *testing.T) {
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		h := NewCreateAPIKeyHandler(ucMock, newDiscardLogger())

		for _, body := range []string{
			`{"time_window":0,"max_requests":5,"blocked_duration":10,"token_ttl":60}`,
			`null`,
			`{}`,
		} {
			req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
			rec := httptest.NewRecorder()

			h.Handle(rec, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", body)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			var resp errorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, "invalid parameters", resp.Error)
		}
	})

	t.Run("returns 500 with application/json when use case fails", func(t *testing.T) {
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		ucMock.EXPECT().
			CreateToken(mock.Anything, 5, 2, 10, 60).
			Return(nil, errors.New("storage failure")).
			Once()

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		h := NewCreateAPIKeyHandler(ucMock, logger)

		body := `{"time_window":5,"max_requests":2,"blocked_duration":10,"token_ttl":60}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var resp errorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "failed to create token", resp.Error)
		assert.Contains(t, logBuf.String(), "failed to create api token")
	})

	t.Run("returns 500 without panicking when use case returns nil config and nil error", func(t *testing.T) {
		ucMock := usecasemock.NewMockRateLimiterUseCase(t)
		ucMock.EXPECT().
			CreateToken(mock.Anything, 5, 2, 10, 60).
			Return(nil, nil).
			Once()

		h := NewCreateAPIKeyHandler(ucMock, newDiscardLogger())

		body := `{"time_window":5,"max_requests":2,"blocked_duration":10,"token_ttl":60}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		rec := httptest.NewRecorder()

		require.NotPanics(t, func() {
			h.Handle(rec, req)
		})
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	})

	t.Run("returns 500 when use case is nil", func(t *testing.T) {
		h := NewCreateAPIKeyHandler(nil, newDiscardLogger())

		body := `{"time_window":5,"max_requests":2,"blocked_duration":10,"token_ttl":0}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var resp errorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "failed to create token", resp.Error)
	})
}

func TestDecodeCreateAPIKeyRequest(t *testing.T) {
	tests := []struct {
		name        string
		body        io.Reader
		want        dto.CreateAPIKeyRequest
		wantErr     bool
		wantMaxByte bool
	}{
		{
			name: "valid complete payload",
			body: strings.NewReader(`{"time_window":10,"max_requests":5,"blocked_duration":30,"token_ttl":60}`),
			want: dto.CreateAPIKeyRequest{TimeWindow: 10, MaxRequests: 5, BlockedDuration: 30, TokenTTL: 60},
		},
		{
			name: "valid payload with omitted token_ttl",
			body: strings.NewReader(`{"time_window":10,"max_requests":5,"blocked_duration":30}`),
			want: dto.CreateAPIKeyRequest{TimeWindow: 10, MaxRequests: 5, BlockedDuration: 30, TokenTTL: 0},
		},
		{name: "nil body", body: nil, wantErr: true},
		{name: "empty body", body: strings.NewReader(""), wantErr: true},
		{name: "invalid JSON syntax", body: strings.NewReader("{bad-json}"), wantErr: true},
		{name: "wrong field type string for int", body: strings.NewReader(`{"time_window":"5","max_requests":5,"blocked_duration":10}`), wantErr: true},
		{name: "wrong field type float for int", body: strings.NewReader(`{"time_window":5.5,"max_requests":5,"blocked_duration":10}`), wantErr: true},
		{name: "unknown JSON field rejected", body: strings.NewReader(`{"time_window":5,"max_requests":5,"blocked_duration":10,"tokn_ttl":60}`), wantErr: true},
		{name: "trailing JSON object rejected", body: strings.NewReader(`{"time_window":5,"max_requests":5,"blocked_duration":10} {"extra":1}`), wantErr: true},
		{name: "trailing garbage rejected", body: strings.NewReader(`{"time_window":5,"max_requests":5,"blocked_duration":10} trailing`), wantErr: true},
		{
			name:        "oversized payload triggers MaxBytesError",
			body:        strings.NewReader(`{"time_window":5,"max_requests":5,"blocked_duration":10,"extra":"` + strings.Repeat("x", maxAPIKeyRequestBodyBytes) + `"}`),
			wantErr:     true,
			wantMaxByte: true,
		},
		{
			name:        "valid JSON followed by oversized trailing whitespace triggers MaxBytesError",
			body:        strings.NewReader(`{"time_window":5,"max_requests":5,"blocked_duration":10}` + strings.Repeat(" ", maxAPIKeyRequestBodyBytes)),
			wantErr:     true,
			wantMaxByte: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api-key", tc.body)
			if tc.body == nil {
				req.Body = nil
			}
			rec := httptest.NewRecorder()

			got, err := decodeCreateAPIKeyRequest(rec, req)
			if tc.wantErr {
				require.Error(t, err)
				if tc.wantMaxByte {
					var maxErr *http.MaxBytesError
					assert.ErrorAs(t, err, &maxErr)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateCreateAPIKeyRequest(t *testing.T) {
	tests := []struct {
		name    string
		req     dto.CreateAPIKeyRequest
		wantErr bool
	}{
		{name: "valid minimal values with zero TTL", req: dto.CreateAPIKeyRequest{TimeWindow: 1, MaxRequests: 1, BlockedDuration: 1, TokenTTL: 0}},
		{name: "valid with positive TTL", req: dto.CreateAPIKeyRequest{TimeWindow: 10, MaxRequests: 5, BlockedDuration: 30, TokenTTL: 60}},
		{name: "zero struct", req: dto.CreateAPIKeyRequest{}, wantErr: true},
		{name: "zero time_window", req: dto.CreateAPIKeyRequest{TimeWindow: 0, MaxRequests: 5, BlockedDuration: 10, TokenTTL: 60}, wantErr: true},
		{name: "negative time_window", req: dto.CreateAPIKeyRequest{TimeWindow: -1, MaxRequests: 5, BlockedDuration: 10, TokenTTL: 60}, wantErr: true},
		{name: "zero max_requests", req: dto.CreateAPIKeyRequest{TimeWindow: 5, MaxRequests: 0, BlockedDuration: 10, TokenTTL: 60}, wantErr: true},
		{name: "negative max_requests", req: dto.CreateAPIKeyRequest{TimeWindow: 5, MaxRequests: -3, BlockedDuration: 10, TokenTTL: 60}, wantErr: true},
		{name: "zero blocked_duration", req: dto.CreateAPIKeyRequest{TimeWindow: 5, MaxRequests: 5, BlockedDuration: 0, TokenTTL: 60}, wantErr: true},
		{name: "negative blocked_duration", req: dto.CreateAPIKeyRequest{TimeWindow: 5, MaxRequests: 5, BlockedDuration: -10, TokenTTL: 60}, wantErr: true},
		{name: "negative token_ttl", req: dto.CreateAPIKeyRequest{TimeWindow: 5, MaxRequests: 5, BlockedDuration: 10, TokenTTL: -1}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCreateAPIKeyRequest(tc.req)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResolveTokenExpiration(t *testing.T) {
	created := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	explicit := created.Add(2 * time.Hour)

	t.Run("returns explicit ExpiresAt when non-zero", func(t *testing.T) {
		cfg := &entity.TokenConfig{CreatedAt: created, ExpiresAt: explicit, TokenTTLSeconds: 60}
		assert.Equal(t, explicit, resolveTokenExpiration(cfg))
	})

	t.Run("computes expiration from CreatedAt and TokenTTLSeconds when ExpiresAt is zero", func(t *testing.T) {
		cfg := &entity.TokenConfig{CreatedAt: created, TokenTTLSeconds: 90}
		assert.Equal(t, created.Add(90*time.Second), resolveTokenExpiration(cfg))
	})
}
