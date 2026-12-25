package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a","unexpected":true}`))
	var dst payload
	if err := DecodeJSON(httptest.NewRecorder(), req, &dst); err == nil {
		t.Fatal("expected DecodeJSON to reject unknown JSON fields")
	}
}

func TestDecodeJSONAcceptsKnownFields(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a"}`))
	var dst payload
	if err := DecodeJSON(httptest.NewRecorder(), req, &dst); err != nil {
		t.Fatalf("DecodeJSON returned error: %v", err)
	}
	if dst.Name != "a" {
		t.Fatalf("decoded name = %q, want %q", dst.Name, "a")
	}
}

func TestDecodeJSONRejectsBodyOver64KiB(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	body := `{"name":"` + strings.Repeat("a", 1<<20) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	var dst payload
	err := DecodeJSON(httptest.NewRecorder(), req, &dst)
	if !errors.Is(err, ErrRequestBodyTooLarge) {
		t.Fatalf("DecodeJSON returned %v, want ErrRequestBodyTooLarge", err)
	}
}

func TestDecodeJSONAcceptsBodyJustUnderLimit(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	// `{"name":"` (9 bytes) + name + `"}` (2 bytes) == MaxJSONBodyBytes-1.
	nameLen := int(MaxJSONBodyBytes) - 12
	body := `{"name":"` + strings.Repeat("a", nameLen) + `"}`
	if int64(len(body)) != MaxJSONBodyBytes-1 {
		t.Fatalf("test body length = %d, want %d", len(body), MaxJSONBodyBytes-1)
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	var dst payload
	if err := DecodeJSON(httptest.NewRecorder(), req, &dst); err != nil {
		t.Fatalf("DecodeJSON returned error: %v", err)
	}
	if len(dst.Name) != nameLen {
		t.Fatalf("decoded name length = %d, want %d", len(dst.Name), nameLen)
	}
}

func TestWriteDecodeError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteDecodeError(rec, fmt.Errorf("decode: %w", ErrRequestBodyTooLarge))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	want := `{"error":{"code":"PAYLOAD_TOO_LARGE","message":"request body exceeds 64 KiB limit"}}` + "\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("oversize: body = %q, want %q", got, want)
	}

	rec = httptest.NewRecorder()
	WriteDecodeError(rec, errors.New("unexpected end of JSON input"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	want = `{"error":{"code":"INVALID_REQUEST","message":"invalid request body"}}` + "\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("malformed: body = %q, want %q", got, want)
	}
}

func TestWriteErrorEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusForbidden, "NOT_OWNER", "only the room owner can start a stream")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	want := `{"error":{"code":"NOT_OWNER","message":"only the room owner can start a stream"}}` + "\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestWriteJSONSetsStatusAndContentType(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]bool{"ok": true})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
}

func TestFormatTimeIsUTCRFC3339(t *testing.T) {
	msk := time.FixedZone("MSK", 3*60*60)
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, msk)

	if got, want := FormatTime(ts), "2026-01-02T00:04:05Z"; got != want {
		t.Fatalf("FormatTime = %q, want %q", got, want)
	}
}
