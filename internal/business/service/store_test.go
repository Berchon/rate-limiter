package service_test

import (
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAlgorithm_Valid(t *testing.T) {
	tests := []struct {
		name string
		alg  service.Algorithm
		want bool
	}{
		{name: "fixed_window is valid", alg: service.AlgorithmFixedWindow, want: true},
		{name: "sliding_window is valid", alg: service.AlgorithmSlidingWindow, want: true},
		{name: "empty is invalid", alg: "", want: false},
		{name: "unknown algorithm is invalid", alg: service.Algorithm("token_bucket"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.alg.Valid())
		})
	}
}

func TestParseAlgorithm(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    service.Algorithm
		wantErr string
	}{
		{name: "empty defaults to fixed_window", raw: "", want: service.AlgorithmFixedWindow},
		{name: "fixed_window", raw: "fixed_window", want: service.AlgorithmFixedWindow},
		{name: "sliding_window", raw: "sliding_window", want: service.AlgorithmSlidingWindow},
		{name: "unsupported", raw: "leaky_bucket", wantErr: "unsupported rate-limit algorithm"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.ParseAlgorithm(tc.raw)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
