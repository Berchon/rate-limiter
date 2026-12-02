package service_test

import (
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/stretchr/testify/assert"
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
