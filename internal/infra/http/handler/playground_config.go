package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
)

const (
	maxRuntimeConfigBodyBytes = 1 << 14 // 16 KiB
	noStoreCacheControl       = "no-store, no-cache, must-revalidate"
)

// RuntimeSettingsService gives the playground read and update access to the live rate-limit settings.
type RuntimeSettingsService interface {
	Snapshot() usecase.RuntimeSettings
	Update(usecase.RuntimeSettings) error
}

// updateRuntimeConfigRequest is the PUT /playground/config body; every field is required.
type updateRuntimeConfigRequest struct {
	RateLimitAlgorithm      *string `json:"rate_limit_algorithm"`
	FailOpen                *bool   `json:"fail_open"`
	RateByIPTimeWindow      *int    `json:"rate_by_ip_time_window"`
	RateByIPMaxRequests     *int    `json:"rate_by_ip_max_requests"`
	RateByIPBlockedDuration *int    `json:"rate_by_ip_blocked_duration"`
	EnableTokenLimiting     *bool   `json:"enable_token_limiting"`
	DefaultTokenTTL         *int    `json:"default_token_ttl"`
}

func (h *playgroundHandler) handleConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", noStoreCacheControl)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		h.response.RequestResponse(w, r, h.currentConfig(), http.StatusOK)
	case http.MethodPut:
		h.updateConfig(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		h.writeError(w, r, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *playgroundHandler) currentConfig() PlaygroundConfig {
	cfg := h.config
	if h.runtime == nil {
		return cfg
	}

	s := h.runtime.Snapshot()
	cfg.RateLimitAlgorithm = string(s.Algorithm)
	cfg.FailOpen = s.FailOpen
	cfg.RateByIPTimeWindow = s.IPTimeWindowSec
	cfg.RateByIPMaxRequests = s.IPMaxRequests
	cfg.RateByIPBlockedDuration = s.IPBlockedDuration
	cfg.EnableTokenLimiting = s.EnableTokenLimiting
	cfg.DefaultTokenTTL = s.DefaultTokenTTL
	return cfg
}

func (h *playgroundHandler) updateConfig(w http.ResponseWriter, r *http.Request) {
	if h.runtime == nil {
		h.writeError(w, r, "runtime configuration is not available", http.StatusNotImplemented)
		return
	}

	req, err := decodeStrictJSON[updateRuntimeConfigRequest](w, r, maxRuntimeConfigBodyBytes)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.writeError(w, r, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		h.writeError(w, r, "invalid request body", http.StatusBadRequest)
		return
	}

	settings, err := req.toRuntimeSettings()
	if err != nil {
		h.writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	if err := h.runtime.Update(settings); err != nil {
		h.writeUpdateError(w, r, err)
		return
	}

	h.response.RequestResponse(w, r, h.currentConfig(), http.StatusOK)
}

func (h *playgroundHandler) writeUpdateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, usecase.ErrInvalidRuntimeSettings):
		h.writeError(w, r, err.Error(), http.StatusBadRequest)
	case errors.Is(err, usecase.ErrAlgorithmSwitchUnsupported):
		h.writeError(w, r, "the active storage backend cannot switch algorithm at runtime", http.StatusConflict)
	default:
		h.logger.ErrorContext(r.Context(), "failed to update runtime settings", "error", err)
		h.writeError(w, r, "failed to update runtime configuration", http.StatusInternalServerError)
	}
}

func (h *playgroundHandler) writeError(w http.ResponseWriter, r *http.Request, message string, statusCode int) {
	h.response.RequestResponse(w, r, errorResponse{Error: message}, statusCode)
}

func (req updateRuntimeConfigRequest) toRuntimeSettings() (usecase.RuntimeSettings, error) {
	if missing := req.missingFields(); len(missing) > 0 {
		return usecase.RuntimeSettings{}, errors.New("missing required fields: " + strings.Join(missing, ", "))
	}

	return usecase.RuntimeSettings{
		RateLimiterConfig: usecase.RateLimiterConfig{
			IPMaxRequests:       *req.RateByIPMaxRequests,
			IPTimeWindowSec:     *req.RateByIPTimeWindow,
			IPBlockedDuration:   *req.RateByIPBlockedDuration,
			EnableTokenLimiting: *req.EnableTokenLimiting,
			DefaultTokenTTL:     *req.DefaultTokenTTL,
		},
		FailOpen:  *req.FailOpen,
		Algorithm: service.Algorithm(strings.ToLower(strings.TrimSpace(*req.RateLimitAlgorithm))),
	}, nil
}

func (req updateRuntimeConfigRequest) missingFields() []string {
	var missing []string
	add := func(isNil bool, name string) {
		if isNil {
			missing = append(missing, name)
		}
	}

	add(req.RateLimitAlgorithm == nil, "rate_limit_algorithm")
	add(req.FailOpen == nil, "fail_open")
	add(req.RateByIPTimeWindow == nil, "rate_by_ip_time_window")
	add(req.RateByIPMaxRequests == nil, "rate_by_ip_max_requests")
	add(req.RateByIPBlockedDuration == nil, "rate_by_ip_blocked_duration")
	add(req.EnableTokenLimiting == nil, "enable_token_limiting")
	add(req.DefaultTokenTTL == nil, "default_token_ttl")
	return missing
}
