package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingReadFS struct{}

func (failingReadFS) Open(name string) (fs.File, error) {
	if name == "index.html" {
		return &failingReadFile{}, nil
	}
	return nil, fs.ErrNotExist
}

type failingReadFile struct{}

func (failingReadFile) Stat() (fs.FileInfo, error) {
	return failingFileInfo{name: "index.html"}, nil
}
func (failingReadFile) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (failingReadFile) Close() error             { return nil }

type failingFileInfo struct{ name string }

func (f failingFileInfo) Name() string       { return f.name }
func (f failingFileInfo) Size() int64        { return 10 }
func (f failingFileInfo) Mode() fs.FileMode  { return 0o444 }
func (f failingFileInfo) ModTime() time.Time { return time.Time{} }
func (f failingFileInfo) IsDir() bool        { return false }
func (f failingFileInfo) Sys() any           { return nil }

func TestPlaygroundHandler_Handle(t *testing.T) {
	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("serves all allowlisted embedded assets with no-store Cache-Control and rejects disallowed paths", func(t *testing.T) {
		h := NewPlaygroundHandler(PlaygroundConfig{}, nil)

		const expectedCacheControl = "no-store, no-cache, must-revalidate"
		require.Len(t, allowedPlaygroundAssets, 15)

		for routePath, assetName := range allowedPlaygroundAssets {
			t.Run("allowlisted "+routePath, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, routePath, nil)
				rec := httptest.NewRecorder()

				h.Handle(rec, req)

				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, expectedCacheControl, rec.Header().Get("Cache-Control"))
				assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
				assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
				assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
				assert.Equal(t, playgroundCSP, rec.Header().Get("Content-Security-Policy"))
				assert.NotEmpty(t, rec.Body.String())

				switch {
				case strings.HasSuffix(assetName, ".html"):
					assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
					assert.Contains(t, rec.Body.String(), "Rate Limiter Playground")
				case strings.HasSuffix(assetName, ".css"):
					assert.Contains(t, rec.Header().Get("Content-Type"), "text/css")
				case strings.HasSuffix(assetName, ".js"):
					assert.Contains(t, rec.Header().Get("Content-Type"), "javascript")
				}
			})
		}

		disallowed := []string{
			"/playground/",
			"/assets/missing.js",
			"/assets/../embed.go",
			"/assets/js/../../embed.go",
			"/assets/",
			"/other",
		}
		for _, badPath := range disallowed {
			t.Run("disallowed "+badPath, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, badPath, nil)
				rec := httptest.NewRecorder()

				h.Handle(rec, req)

				assert.Equal(t, http.StatusNotFound, rec.Code)
			})
		}
	})

	t.Run("returns 500 when assets fs is nil but still serves /playground/config", func(t *testing.T) {
		h := NewPlaygroundHandlerWithFS(nil, PlaygroundConfig{StorageType: "memory"}, discardLogger)

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		h.Handle(rec, req)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)

		cfgReq := httptest.NewRequest(http.MethodGet, "/playground/config", nil)
		cfgRec := httptest.NewRecorder()
		h.Handle(cfgRec, cfgReq)
		assert.Equal(t, http.StatusOK, cfgRec.Code)
		assert.Equal(t, "no-store, no-cache, must-revalidate", cfgRec.Header().Get("Cache-Control"))
	})

	t.Run("returns 404 when allowlisted asset is missing from FS", func(t *testing.T) {
		h := NewPlaygroundHandlerWithFS(fstest.MapFS{}, PlaygroundConfig{}, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("returns 500 and logs error when reading asset fails", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		h := NewPlaygroundHandlerWithFS(failingReadFS{}, PlaygroundConfig{}, logger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Contains(t, logBuf.String(), "failed to read playground asset")
	})

	t.Run("returns 404 when asset is a directory", func(t *testing.T) {
		memFS := fstest.MapFS{
			"index.html/nested.txt": {Data: []byte("hello")},
		}
		h := NewPlaygroundHandlerWithFS(memFS, PlaygroundConfig{}, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("handles response write failure gracefully and logs error", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		memFS := fstest.MapFS{
			"index.html": {Data: []byte("<html>ok</html>")},
		}
		h := NewPlaygroundHandlerWithFS(memFS, PlaygroundConfig{}, logger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		w := &failingResponseWriter{}

		require.NotPanics(t, func() {
			h.Handle(w, req)
		})
		assert.Equal(t, http.StatusOK, w.statusCode)
		assert.Contains(t, logBuf.String(), "failed to write playground response")
	})

	t.Run("serves runtime config as JSON with no-store Cache-Control", func(t *testing.T) {
		cfg := PlaygroundConfig{
			StorageType:             "redis",
			RateLimitAlgorithm:      "sliding_window",
			FailOpen:                true,
			RateByIPTimeWindow:      10,
			RateByIPMaxRequests:     5,
			RateByIPBlockedDuration: 30,
			EnableTokenLimiting:     true,
			DefaultTokenTTL:         60,
		}
		h := NewPlaygroundHandler(cfg, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/playground/config", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
		assert.Equal(t, "no-store, no-cache, must-revalidate", rec.Header().Get("Cache-Control"))
		var got PlaygroundConfig
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, cfg, got)
	})
}

type failingResponseWriter struct {
	header     http.Header
	statusCode int
}

func (w *failingResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *failingResponseWriter) WriteHeader(statusCode int) {
	w.statusCode = statusCode
}

func (w *failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}
