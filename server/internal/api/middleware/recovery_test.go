package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRecoveryReturnsJSONErrorEnvelope(t *testing.T) {
	h := Recovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %q", ct)
	}
	want := "{\"error\":{\"code\":\"INTERNAL_ERROR\",\"message\":\"internal server error\"}}\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("unexpected response body:\n got: %q\nwant: %q", got, want)
	}
}
