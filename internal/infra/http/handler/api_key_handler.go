package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
)

const maxAPIKeyRequestBodyBytes = 1 << 20 // 1 MiB

// CreateAPIKeyRequest represents the HTTP payload for creating a rate-limited API token.
type CreateAPIKeyRequest struct {
	TimeWindow      int `json:"time_window"`      // Window duration in seconds for counting requests
	MaxRequests     int `json:"max_requests"`     // Maximum number of requests allowed per window
	BlockedDuration int `json:"blocked_duration"` // Duration in seconds to block the key when exceeded
	TokenTTL        int `json:"token_ttl"`        // Token time-to-live in seconds
}

// CreateAPIKeyResponse represents the HTTP response returned after creating an API token.
type CreateAPIKeyResponse struct {
	Token           string `json:"token"`
	TimeWindow      int    `json:"time_window"`      // Window duration in seconds for counting requests
	MaxRequests     int    `json:"max_requests"`     // Maximum number of requests allowed per window
	BlockedDuration int    `json:"blocked_duration"` // Duration in seconds to block the key when exceeded
	CreatedAt       string `json:"created_at"`       // Creation timestamp in RFC3339 format
	ExpiresAt       string `json:"expires_at"`       // Expiration timestamp in RFC3339 format
}

// TokenCreator creates and persists a rate-limited API token configuration.
type TokenCreator interface {
	CreateToken(ctx context.Context, timeWindow, maxRequests, blockedDuration, tokenTTL int) (*entity.TokenConfig, error)
}

// CreateAPIKeyHandler handles HTTP requests for generating rate-limited API keys.
type CreateAPIKeyHandler interface {
	HTTPHandler
}

type createAPIKeyHandler struct {
	creator  TokenCreator
	response *ResponseHandler
	logger   *slog.Logger
}

// NewCreateAPIKeyHandler creates a new CreateAPIKeyHandler with the given token creator and logger.
func NewCreateAPIKeyHandler(creator TokenCreator, logger *slog.Logger) CreateAPIKeyHandler {
	if logger == nil {
		logger = slog.Default()
	}

	return &createAPIKeyHandler{
		creator:  creator,
		response: NewResponseHandler(logger),
		logger:   logger,
	}
}

// Handle processes POST /api-key requests, validating rate-limit parameters and returning the generated token.
func (h *createAPIKeyHandler) Handle(w http.ResponseWriter, r *http.Request) {
	req, err := decodeCreateAPIKeyRequest(w, r)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.writeError(w, r, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		h.writeError(w, r, "invalid request body", http.StatusBadRequest)
		return
	}

	if err := validateCreateAPIKeyRequest(req); err != nil {
		h.writeError(w, r, "invalid parameters", http.StatusBadRequest)
		return
	}

	tokenCfg, err := h.createToken(r.Context(), req)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to create api token", "error", err)
		h.writeError(w, r, "failed to create token", http.StatusInternalServerError)
		return
	}

	h.response.RequestResponse(w, r, toCreateAPIKeyResponse(tokenCfg), http.StatusCreated)
}

func (h *createAPIKeyHandler) createToken(ctx context.Context, req CreateAPIKeyRequest) (*entity.TokenConfig, error) {
	if h.creator == nil {
		return nil, errors.New("token creator is nil")
	}

	tokenCfg, err := h.creator.CreateToken(ctx, req.TimeWindow, req.MaxRequests, req.BlockedDuration, req.TokenTTL)
	if err != nil {
		return nil, err
	}
	if tokenCfg == nil {
		return nil, errors.New("rate limiter returned nil token config")
	}
	return tokenCfg, nil
}

func (h *createAPIKeyHandler) writeError(w http.ResponseWriter, r *http.Request, message string, statusCode int) {
	h.response.RequestResponse(w, r, errorResponse{Error: message}, statusCode)
}

func decodeCreateAPIKeyRequest(w http.ResponseWriter, r *http.Request) (CreateAPIKeyRequest, error) {
	return decodeStrictJSON[CreateAPIKeyRequest](w, r, maxAPIKeyRequestBodyBytes)
}

func validateCreateAPIKeyRequest(req CreateAPIKeyRequest) error {
	if req.TimeWindow <= 0 || req.MaxRequests <= 0 || req.BlockedDuration <= 0 || req.TokenTTL < 0 {
		return errors.New("invalid rate limit parameters")
	}

	return nil
}

func toCreateAPIKeyResponse(cfg *entity.TokenConfig) CreateAPIKeyResponse {
	return CreateAPIKeyResponse{
		Token:           cfg.Token,
		TimeWindow:      cfg.TimeWindowSeconds,
		MaxRequests:     cfg.MaxRequests,
		BlockedDuration: cfg.BlockedDurationSeconds,
		CreatedAt:       cfg.CreatedAt.Format(time.RFC3339),
		ExpiresAt:       resolveTokenExpiration(cfg).Format(time.RFC3339),
	}
}

func resolveTokenExpiration(cfg *entity.TokenConfig) time.Time {
	if !cfg.ExpiresAt.IsZero() {
		return cfg.ExpiresAt
	}

	return cfg.CreatedAt.Add(time.Duration(cfg.TokenTTLSeconds) * time.Second)
}
