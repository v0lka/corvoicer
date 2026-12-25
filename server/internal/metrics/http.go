package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "corvoicer_http_requests_total",
		Help: "Total HTTP requests by method and response status code.",
	}, []string{"method", "code"})

	httpRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "corvoicer_http_request_duration_seconds",
		Help:    "HTTP request latency in seconds, by method.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method"})
)

// HTTPMiddleware counts every request (corvoicer_http_requests_total, labeled
// by method and response status code) and records its latency
// (corvoicer_http_request_duration_seconds, labeled by method). The method
// label is normalized by normalizeMethod to a closed set, so clients cannot
// grow the metric cardinality with arbitrary method tokens. It is wired
// as the outermost middleware, so responses produced by every inner layer —
// including 429 rejections from the rate limiter and the 500s Recovery writes
// for panics — are counted with their real status code.
func HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		method := normalizeMethod(r.Method)
		httpRequests.WithLabelValues(method, strconv.Itoa(sw.status)).Inc()
		httpRequestDuration.WithLabelValues(method).Observe(time.Since(start).Seconds())
	})
}

// normalizeMethod maps the request method to a fixed label set: the nine
// RFC 9110 methods, or "other" for anything else. net/http validates only
// token grammar, so r.Method is a fully client-controlled string — and every
// distinct Prometheus label value creates a permanent child series in both
// HTTP metric families. Mapping to a closed set bounds the method label's
// cardinality at ten no matter what clients send.
func normalizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
		http.MethodConnect, http.MethodTrace:
		return method
	default:
		return "other"
	}
}

// statusWriter records the status code the inner handler wrote, defaulting
// to 200 when the handler only wrote a body.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Handler serves the Prometheus exposition format from the default registry:
// the corvoicer_* metrics registered by this package plus the go_/process_
// collectors the client registers with the default registry on import.
func Handler() http.Handler {
	return promhttp.Handler()
}
