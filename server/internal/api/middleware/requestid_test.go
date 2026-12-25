package middleware

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func assertRequestIDFormat(t *testing.T, id string) {
	t.Helper()
	if len(id) != 2*requestIDBytes {
		t.Fatalf("expected %d hex characters, got %d: %q", 2*requestIDBytes, len(id), id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("expected hex-encoded request id, got %q: %v", id, err)
	}
}

func TestRequestIDSetsResponseHeader(t *testing.T) {
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	id := rec.Header().Get(HeaderRequestID)
	if id == "" {
		t.Fatal("expected non-empty X-Request-ID response header")
	}
	assertRequestIDFormat(t, id)
}

func TestRequestIDUniquePerRequest(t *testing.T) {
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	seen := make(map[string]struct{})
	for i := 0; i < 64; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		id := rec.Header().Get(HeaderRequestID)
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate request id across requests: %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestRequestIDIgnoresClientSuppliedHeader(t *testing.T) {
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderRequestID, "client-supplied-id")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get(HeaderRequestID); got == "client-supplied-id" {
		t.Fatalf("client-supplied request id was echoed instead of a server-generated one: %q", got)
	}
}

func TestRequestIDStoredInContext(t *testing.T) {
	var fromContext string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fromContext = RequestIDFromContext(r.Context())
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if fromContext == "" {
		t.Fatal("expected request id in request context")
	}
	if fromContext != rec.Header().Get(HeaderRequestID) {
		t.Fatalf("context id %q does not match response header %q", fromContext, rec.Header().Get(HeaderRequestID))
	}
}

func TestRequestIDFromContextWithoutMiddleware(t *testing.T) {
	if got := RequestIDFromContext(context.Background()); got != "" {
		t.Fatalf("expected empty request id for context.Background(), got %q", got)
	}
	if got := RequestIDFromContext(context.TODO()); got != "" {
		t.Fatalf("expected empty request id for context.TODO(), got %q", got)
	}
}

func TestLoggerIncludesRequestID(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := RequestID(Logger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/rooms", nil))

	headerID := rec.Header().Get(HeaderRequestID)
	if headerID == "" {
		t.Fatal("expected non-empty X-Request-ID response header")
	}
	if rec.Code != http.StatusTeapot {
		t.Fatalf("expected status %d, got %d", http.StatusTeapot, rec.Code)
	}

	var entry struct {
		Msg       string `json:"msg"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("failed to parse log line %q: %v", buf.String(), err)
	}
	if entry.Msg != "request" {
		t.Fatalf("unexpected log message: %q", entry.Msg)
	}
	if entry.RequestID == "" {
		t.Fatalf("request log line has no request_id: %s", buf.String())
	}
	if entry.RequestID != headerID {
		t.Fatalf("log request_id %q does not match response header %q", entry.RequestID, headerID)
	}
}

func TestRecoveryLogIncludesRequestID(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := RequestID(Recovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))

	headerID := rec.Header().Get(HeaderRequestID)
	if headerID == "" {
		t.Fatal("expected X-Request-ID header on the panic response")
	}

	var entry struct {
		Msg       string `json:"msg"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("failed to parse log line %q: %v", buf.String(), err)
	}
	if entry.Msg != "panic recovered" {
		t.Fatalf("unexpected log message: %q", entry.Msg)
	}
	if entry.RequestID != headerID {
		t.Fatalf("panic log request_id %q does not match response header %q", entry.RequestID, headerID)
	}
}
