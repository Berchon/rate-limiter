package playground

import (
	"io/fs"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssetsFS(t *testing.T) {
	assets, err := AssetsFS()
	require.NoError(t, err)
	require.NotNil(t, assets)

	expectedFiles := []string{
		"index.html",
		"css/theme.css",
		"css/layout.css",
		"css/components.css",
		"css/runtime-config.css",
		"css/telemetry.css",
		"js/logic.js",
		"js/state.js",
		"js/api.js",
		"js/dom.js",
		"js/runtime-config.js",
		"js/tooltips.js",
		"js/thermometer.js",
		"js/main.js",
	}

	for _, name := range expectedFiles {
		data, readErr := fs.ReadFile(assets, name)
		require.NoError(t, readErr, "asset %s should be readable", name)
		assert.NotEmpty(t, data, "asset %s should not be empty", name)
		assert.NotContains(t, string(data), "localhost:8080", "asset %s should not hardcode localhost:8080", name)
	}

	indexBytes, err := fs.ReadFile(assets, "index.html")
	require.NoError(t, err)
	refPattern := regexp.MustCompile(`(?:href|src)="/assets/([^"]+)"`)
	matches := refPattern.FindAllStringSubmatch(string(indexBytes), -1)
	require.NotEmpty(t, matches, "index.html must reference playground assets")
	for _, m := range matches {
		_, statErr := fs.Stat(assets, m[1])
		assert.NoError(t, statErr, "asset referenced in index.html must exist in AssetsFS: %s", m[1])
	}
}
