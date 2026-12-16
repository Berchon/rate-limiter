package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeStrictJSON(t *testing.T) {
	type samplePayload struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	const maxBytes = 64

	tests := []struct {
		name        string
		body        io.Reader
		want        samplePayload
		wantErr     string
		wantMaxByte bool
	}{
		{
			name: "valid complete JSON document",
			body: strings.NewReader(`{"name":"demo","count":3}`),
			want: samplePayload{Name: "demo", Count: 3},
		},
		{
			name: "valid JSON with surrounding whitespace",
			body: strings.NewReader("  \n {\"name\":\"ok\",\"count\":1} \t\n "),
			want: samplePayload{Name: "ok", Count: 1},
		},
		{
			name:    "nil request body",
			body:    nil,
			wantErr: "request body is nil",
		},
		{
			name:    "empty body",
			body:    strings.NewReader(""),
			wantErr: "EOF",
		},
		{
			name:    "malformed JSON syntax",
			body:    strings.NewReader(`{"name":`),
			wantErr: "unexpected EOF",
		},
		{
			name:    "wrong field type",
			body:    strings.NewReader(`{"name":"demo","count":"three"}`),
			wantErr: "cannot unmarshal",
		},
		{
			name:    "unknown field rejected",
			body:    strings.NewReader(`{"name":"demo","count":1,"extra":true}`),
			wantErr: "unknown field",
		},
		{
			name:    "trailing JSON object rejected",
			body:    strings.NewReader(`{"name":"a","count":1}{"name":"b"}`),
			wantErr: "unexpected trailing data",
		},
		{
			name:    "trailing garbage rejected",
			body:    strings.NewReader(`{"name":"a","count":1} garbage`),
			wantErr: "unexpected trailing data",
		},
		{
			name:        "oversized JSON triggers MaxBytesError",
			body:        strings.NewReader(`{"name":"` + strings.Repeat("a", maxBytes) + `","count":1}`),
			wantMaxByte: true,
		},
		{
			name:        "valid JSON followed by oversized trailing whitespace triggers MaxBytesError",
			body:        strings.NewReader(`{"name":"a","count":1}` + strings.Repeat(" ", maxBytes)),
			wantMaxByte: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/test", tc.body)
			if tc.body == nil {
				req.Body = nil
			}
			rec := httptest.NewRecorder()

			got, err := decodeStrictJSON[samplePayload](rec, req, maxBytes)
			if tc.wantMaxByte {
				require.Error(t, err)
				var maxErr *http.MaxBytesError
				assert.ErrorAs(t, err, &maxErr)
				return
			}
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
