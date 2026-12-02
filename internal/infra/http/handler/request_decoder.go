package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// decodeStrictJSON reads a single JSON document of at most maxBytes from the request body into T,
// rejecting unknown fields and trailing data.
func decodeStrictJSON[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, error) {
	var zero T
	if r.Body == nil {
		return zero, errors.New("request body is nil")
	}

	reader := http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(reader)
	dec.DisallowUnknownFields()

	var req T
	if err := dec.Decode(&req); err != nil {
		return zero, err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return zero, err
		}
		return zero, errors.New("unexpected trailing data")
	}

	return req, nil
}
