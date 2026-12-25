package middleware

import "net/http"

// CORS returns middleware that allows cross-origin requests from the given
// origins only. Each entry must match the request's Origin header exactly.
//
// When allowed is empty, no CORS headers are emitted at all and every request
// (including OPTIONS) is passed through — the API is same-origin only.
//
// When the Origin header matches an allowed origin, the response carries
// Access-Control-Allow-Origin (echoing the origin), Allow-Methods, Allow-Headers
// and Vary: Origin; a preflight OPTIONS request short-circuits with 204 without
// calling the next handler. Requests with a missing or non-matching Origin are
// passed through without CORS headers.
func CORS(allowed []string) func(http.Handler) http.Handler {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, origin := range allowed {
		allowedSet[origin] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			if _, ok := allowedSet[origin]; !ok {
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Vary", "Origin")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
