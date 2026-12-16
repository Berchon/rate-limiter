package handler

import (
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"

	"github.com/Berchon/rate-limiter/internal/infra/http/playground"
)

const playgroundCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'"

var allowedPlaygroundAssets = map[string]string{
	"/":                              "index.html",
	"/playground":                    "index.html",
	"/assets/css/theme.css":          "css/theme.css",
	"/assets/css/layout.css":         "css/layout.css",
	"/assets/css/components.css":     "css/components.css",
	"/assets/css/runtime-config.css": "css/runtime-config.css",
	"/assets/css/telemetry.css":      "css/telemetry.css",
	"/assets/js/logic.js":            "js/logic.js",
	"/assets/js/state.js":            "js/state.js",
	"/assets/js/api.js":              "js/api.js",
	"/assets/js/dom.js":              "js/dom.js",
	"/assets/js/runtime-config.js":   "js/runtime-config.js",
	"/assets/js/tooltips.js":         "js/tooltips.js",
	"/assets/js/thermometer.js":      "js/thermometer.js",
	"/assets/js/main.js":             "js/main.js",
}

// PlaygroundHandler serves the embedded interactive rate-limiter playground UI, static assets, and runtime config.
type PlaygroundHandler interface {
	HTTPHandler
}

// PlaygroundConfig exposes non-sensitive runtime rate-limiter settings to the playground UI.
type PlaygroundConfig struct {
	Environment             string `json:"environment"`
	Version                 string `json:"version"`
	StorageType             string `json:"storage_type"`
	RateLimitAlgorithm      string `json:"rate_limit_algorithm"`
	FailOpen                bool   `json:"fail_open"`
	TrustProxy              bool   `json:"trust_proxy"`
	RateByIPTimeWindow      int    `json:"rate_by_ip_time_window"`
	RateByIPMaxRequests     int    `json:"rate_by_ip_max_requests"`
	RateByIPBlockedDuration int    `json:"rate_by_ip_blocked_duration"`
	EnableTokenLimiting     bool   `json:"enable_token_limiting"`
	DefaultTokenTTL         int    `json:"default_token_ttl"`
}

type playgroundHandler struct {
	assets   fs.FS
	config   PlaygroundConfig
	runtime  RuntimeSettingsService
	response *responseHandler
	logger   *slog.Logger
}

// PlaygroundOption customizes optional behavior of a PlaygroundHandler.
type PlaygroundOption func(*playgroundHandler)

// WithRuntimeSettings makes the handler report the live settings from rt and accept updates through PUT /playground/config.
func WithRuntimeSettings(rt RuntimeSettingsService) PlaygroundOption {
	return func(h *playgroundHandler) {
		h.runtime = rt
	}
}

// NewPlaygroundHandler creates a PlaygroundHandler backed by the embedded playground assets.
func NewPlaygroundHandler(cfg PlaygroundConfig, logger *slog.Logger, opts ...PlaygroundOption) PlaygroundHandler {
	assets, err := playground.AssetsFS()
	if err != nil {
		if logger == nil {
			logger = slog.Default()
		}
		logger.Error("failed to initialize playground embedded assets", "error", err)
	}

	return NewPlaygroundHandlerWithFS(assets, cfg, logger, opts...)
}

// NewPlaygroundHandlerWithFS creates a PlaygroundHandler using the provided filesystem and config.
func NewPlaygroundHandlerWithFS(assets fs.FS, cfg PlaygroundConfig, logger *slog.Logger, opts ...PlaygroundOption) PlaygroundHandler {
	if logger == nil {
		logger = slog.Default()
	}

	h := &playgroundHandler{
		assets:   assets,
		config:   cfg,
		response: newResponseHandler(logger),
		logger:   logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h
}

// Handle serves the playground HTML page, static assets under /assets/, and runtime config at /playground/config.
func (h *playgroundHandler) Handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/playground/config" {
		h.handleConfig(w, r)
		return
	}

	if h.assets == nil {
		http.Error(w, "playground assets unavailable", http.StatusInternalServerError)
		return
	}

	assetName, ok := allowedPlaygroundAssets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}

	h.serveFile(w, r, assetName)
}

func (h *playgroundHandler) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	info, err := fs.Stat(h.assets, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	content, err := fs.ReadFile(h.assets, name)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to read playground asset", "asset", name, "error", err)
		http.Error(w, "failed to load playground asset", http.StatusInternalServerError)
		return
	}

	if contentType := mime.TypeByExtension(path.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", noStoreCacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", playgroundCSP)
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write(content); err != nil {
		h.logger.ErrorContext(r.Context(), "failed to write playground response", "asset", name, "error", err)
	}
}
