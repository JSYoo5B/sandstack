package identity

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
)

func pathParam(r *http.Request, name string) string {
	value := chi.URLParam(r, name)
	// Chi captures escaped parameters when it uses RawPath for routing.
	if r.URL.RawPath != "" {
		value, _ = url.PathUnescape(value)
	}
	return value
}

// Flask string route parameters cannot contain a decoded slash.
func rejectDecodedSlashes(names ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, name := range names {
				if strings.Contains(pathParam(r, name), "/") {
					writeUnknownURL(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
