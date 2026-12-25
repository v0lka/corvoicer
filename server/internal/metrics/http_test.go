package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestHTTPMiddlewareIncrementsRequestCounterByCode(t *testing.T) {
	before204 := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "204"))
	before404 := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "404"))
	before200 := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "200"))

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/no-content":
			w.WriteHeader(http.StatusNoContent)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			// No WriteHeader call: the status must default to 200.
			w.Write([]byte("ok"))
		}
	})
	handler := HTTPMiddleware(inner)

	for _, target := range []string{"/no-content", "/missing", "/body-only"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Body.String() == "" && target == "/body-only" {
			t.Fatalf("request to %s lost its body", target)
		}
	}

	if got := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "204")) - before204; got != 1 {
		t.Errorf("counter for GET/204 delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "404")) - before404; got != 1 {
		t.Errorf("counter for GET/404 delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(httpRequests.WithLabelValues("GET", "200")) - before200; got != 1 {
		t.Errorf("counter for GET/200 (implicit) delta = %v, want 1", got)
	}
}

func TestHTTPMiddlewareObservesDurationHistogram(t *testing.T) {
	// A real method no other test in this package sends, so its duration
	// child is created by this test alone.
	const method = http.MethodTrace
	before := testutil.CollectAndCount(httpRequestDuration)

	handler := HTTPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/x", nil))

	if after := testutil.CollectAndCount(httpRequestDuration); after != before+1 {
		t.Errorf("duration histogram gained %d series, want 1", after-before)
	}
}

func TestHTTPMiddlewareNormalizesUnknownMethodToOther(t *testing.T) {
	// net/http validates only token grammar, so clients can send arbitrary
	// method strings. Distinct unknown methods must collapse into a single
	// "other" child instead of creating new series in either family.
	httpRequests.WithLabelValues("other", "200") // ensure the child exists so the delta is observable
	httpRequestDuration.WithLabelValues("other")

	beforeCounter := testutil.ToFloat64(httpRequests.WithLabelValues("other", "200"))
	beforeCounters := testutil.CollectAndCount(httpRequests)
	beforeHistograms := testutil.CollectAndCount(httpRequestDuration)

	handler := HTTPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PROPFIND", "/x", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("XUNIQUE12345", "/x", nil))

	if got := testutil.ToFloat64(httpRequests.WithLabelValues("other", "200")) - beforeCounter; got != 2 {
		t.Errorf("counter for other/200 delta = %v, want 2 (both unknown methods collapse into \"other\")", got)
	}
	if got := testutil.CollectAndCount(httpRequests); got != beforeCounters {
		t.Errorf("counter family gained %d series, want 0", got-beforeCounters)
	}
	if got := testutil.CollectAndCount(httpRequestDuration); got != beforeHistograms {
		t.Errorf("duration histogram gained %d series, want 0 (both unknown methods share the \"other\" child)", got-beforeHistograms)
	}
}

func TestHandlerExposesCorvoicerAndRuntimeMetrics(t *testing.T) {
	// Produce one counted request so the corvoicer_http_* families have
	// samples to expose, and one child for every other counter family (a
	// CounterVec with no children is absent from the exposition).
	HTTPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(
		httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
	IncWebhookEvent("ingress_ended")
	IncWebhookError("verify")
	AddCleanupDeleted("rooms", 0)
	IncCleanupError("rooms")

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("GET /metrics content-type = %q, want text/plain exposition format", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"corvoicer_http_requests_total",
		"corvoicer_http_request_duration_seconds",
		"corvoicer_webhook_events_total",
		"corvoicer_webhook_errors_total",
		"corvoicer_cleanup_deleted_total",
		"corvoicer_cleanup_errors_total",
		"corvoicer_active_rooms",
		"corvoicer_active_participants",
		"corvoicer_active_streams",
		"go_goroutines",
		"process_",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics exposition missing %q", want)
		}
	}
}
