package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const testAllowedOrigin = "https://app.example.com"

func newCORSHandler(t *testing.T, allowed []string, called *bool) http.Handler {
	t.Helper()
	*called = false
	return CORS(allowed)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*called = true
		w.WriteHeader(http.StatusOK)
	}))
}

func newRequest(method, origin string) *http.Request {
	req := httptest.NewRequest(method, "/api/v1/rooms", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

func TestCORSHeaders(t *testing.T) {
	called := false
	h := newCORSHandler(t, []string{testAllowedOrigin}, &called)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodGet, testAllowedOrigin))

	if !called {
		t.Fatal("CORS must pass non-OPTIONS requests to the next handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != testAllowedOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q (echo of the request origin)", got, testAllowedOrigin)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q, want GET, POST, OPTIONS", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "Content-Type, Authorization" {
		t.Errorf("Access-Control-Allow-Headers = %q, want Content-Type, Authorization", got)
	}
	if got := rec.Header().Get("Vary"); got != "Origin" {
		t.Errorf("Vary = %q, want Origin", got)
	}
}

func TestCORSPreflightShortCircuits(t *testing.T) {
	called := false
	h := newCORSHandler(t, []string{testAllowedOrigin}, &called)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodOptions, testAllowedOrigin))

	if called {
		t.Fatal("OPTIONS preflight with an allowed origin must short-circuit and not call the next handler")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != testAllowedOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, testAllowedOrigin)
	}
}

func TestCORSEmptyAllowedListEmitsNoHeaders(t *testing.T) {
	called := false
	h := newCORSHandler(t, nil, &called)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodGet, "https://anything.example"))

	if !called {
		t.Fatal("with an empty allowed list, requests must still reach the next handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty (no CORS headers by default)", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "" {
		t.Errorf("Access-Control-Allow-Methods = %q, want empty", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "" {
		t.Errorf("Access-Control-Allow-Headers = %q, want empty", got)
	}
	if got := rec.Header().Get("Vary"); got != "" {
		t.Errorf("Vary = %q, want empty", got)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d (handler decides, not the middleware)", rec.Code, http.StatusOK)
	}
}

func TestCORSUnknownOriginGetsNoHeaders(t *testing.T) {
	called := false
	h := newCORSHandler(t, []string{testAllowedOrigin}, &called)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodGet, "https://evil.example"))

	if !called {
		t.Fatal("a non-matching origin must still reach the next handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty (origin not allowed)", got)
	}
	if got := rec.Header().Get("Vary"); got != "" {
		t.Errorf("Vary = %q, want empty", got)
	}

	// A preflight from a non-matching origin must not be short-circuited either.
	called = false
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodOptions, "https://evil.example"))
	if !called {
		t.Fatal("OPTIONS with a non-matching origin must reach the next handler")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d (handler decides, not the middleware)", rec.Code, http.StatusOK)
	}
}

func TestCORSNoOriginHeaderPassesThrough(t *testing.T) {
	called := false
	h := newCORSHandler(t, []string{testAllowedOrigin}, &called)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(http.MethodGet, ""))

	if !called {
		t.Fatal("a request without an Origin header must reach the next handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty (no Origin header)", got)
	}
}
