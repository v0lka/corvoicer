package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// MaxJSONBodyBytes is the maximum accepted JSON request body size (64 KiB).
// Bodies larger than this are rejected with 413 PAYLOAD_TOO_LARGE.
const MaxJSONBodyBytes int64 = 64 << 10

// ErrRequestBodyTooLarge is returned by DecodeJSON when the request body
// exceeds MaxJSONBodyBytes.
var ErrRequestBodyTooLarge = errors.New("request body too large")

// DecodeJSON decodes a JSON request body into dst. It rejects unknown fields
// (DisallowUnknownFields) and bodies larger than MaxJSONBodyBytes. The
// ResponseWriter is used by http.MaxBytesReader to mark the connection for
// closing when the limit is exceeded.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return fmt.Errorf("%w: %v", ErrRequestBodyTooLarge, maxErr)
		}
		return err
	}
	return nil
}

// WriteDecodeError writes the uniform error envelope for a DecodeJSON error:
// ErrRequestBodyTooLarge maps to 413 PAYLOAD_TOO_LARGE, anything else is a
// malformed body and maps to 400 INVALID_REQUEST.
func WriteDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrRequestBodyTooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 64 KiB limit")
		return
	}
	WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid request body")
}
