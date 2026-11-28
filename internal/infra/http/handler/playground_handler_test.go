package handler

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

	t.Run("serves embedded index and static assets", func(t *testing.T) {
		h := NewPlaygroundHandler(PlaygroundConfig{}, nil)

		tests := []struct {
			name                string
			path                string
			expectedStatus      int
			expectedContentType string
			expectedBodySubstr  string
		}{
			{
				name:                "root path serves index.html",
				path:                "/",
				expectedStatus:      http.StatusOK,
				expectedContentType: "text/html",
				expectedBodySubstr:  "Rate Limiter Playground",
			},
			{
				name:                "playground path serves index.html",
				path:                "/playground",
				expectedStatus:      http.StatusOK,
				expectedContentType: "text/html",
				expectedBodySubstr:  "Rate Limiter Playground",
			},
			{
				name:                "theme.css served from assets",
				path:                "/assets/css/theme.css",
				expectedStatus:      http.StatusOK,
				expectedContentType: "text/css",
				expectedBodySubstr:  ".container",
			},
			{
				name:                "main.js served from assets",
				path:                "/assets/js/main.js",
				expectedStatus:      http.StatusOK,
				expectedContentType: "javascript",
				expectedBodySubstr:  "sendProtectedRequest",
			},
			{
				name:                "logic.js served from assets",
				path:                "/assets/js/logic.js",
				expectedStatus:      http.StatusOK,
				expectedContentType: "javascript",
				expectedBodySubstr:  "buildCurlCommand",
			},
			{
				name:           "unknown asset returns 404",
				path:           "/assets/missing.js",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "path traversal returns 404",
				path:           "/assets/../embed.go",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "empty asset path returns 404",
				path:           "/assets/",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "unknown route returns 404",
				path:           "/other",
				expectedStatus: http.StatusNotFound,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, tc.path, nil)
				rec := httptest.NewRecorder()

				h.Handle(rec, req)

				assert.Equal(t, tc.expectedStatus, rec.Code)
				if tc.expectedContentType != "" {
					assert.Contains(t, rec.Header().Get("Content-Type"), tc.expectedContentType)
				}
				if tc.expectedBodySubstr != "" {
					assert.Contains(t, rec.Body.String(), tc.expectedBodySubstr)
				}
			})
		}
	})

	t.Run("returns 500 when assets fs is nil", func(t *testing.T) {
		h := NewPlaygroundHandlerWithFS(nil, PlaygroundConfig{}, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("returns 500 when reading asset fails", func(t *testing.T) {
		h := NewPlaygroundHandlerWithFS(failingReadFS{}, PlaygroundConfig{}, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		h.Handle(rec, req)

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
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

	t.Run("handles response write failure gracefully", func(t *testing.T) {
		memFS := fstest.MapFS{
			"index.html": {Data: []byte("<html>ok</html>")},
		}
		h := NewPlaygroundHandlerWithFS(memFS, PlaygroundConfig{}, discardLogger)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		w := &failingResponseWriter{}

		require.NotPanics(t, func() {
			h.Handle(w, req)
		})
		assert.Equal(t, http.StatusOK, w.statusCode)
	})

	t.Run("serves runtime config as JSON", func(t *testing.T) {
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
