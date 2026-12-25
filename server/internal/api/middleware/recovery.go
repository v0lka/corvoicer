package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/vkochetkov/corvoicer/server/internal/api"
)

func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := RequestIDFromContext(r.Context())
		defer func() {
			if err := recover(); err != nil {
				attrs := []any{
					"error", err,
					"stack", string(debug.Stack()),
					"path", r.URL.Path,
				}
				if requestID != "" {
					attrs = append(attrs, "request_id", requestID)
				}
				slog.Error("panic recovered", attrs...)
				api.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
