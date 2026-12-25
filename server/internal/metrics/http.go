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
// (corvoicer_http_request_duration_seconds, labeled by method). It is wired
// as the outermost middleware, so responses produced by every inner layer —
// including 429 rejections from the rate limiter and the 500s Recovery writes
// for panics — are counted with their real status code.
func HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		httpRequests.WithLabelValues(r.Method, strconv.Itoa(sw.status)).Inc()
		httpRequestDuration.WithLabelValues(r.Method).Observe(time.Since(start).Seconds())
	})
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
