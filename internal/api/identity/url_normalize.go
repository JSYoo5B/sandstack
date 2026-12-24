package identity

import (
	"net/http"
	"strings"
)

// NormalizeURLs removes trailing slashes before routing.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/request_processing/middleware/url_normalize.py
func NormalizeURLs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/") {
			next.ServeHTTP(w, r)
			return
		}
		target := *r.URL
		target.Path = strings.TrimRight(target.Path, "/")
		target.RawPath = trimEscapedSlashes(target.RawPath)
		normalized := r.WithContext(r.Context())
		normalized.URL = &target
		next.ServeHTTP(w, normalized)
	})
}

func trimEscapedSlashes(path string) string {
	for {
		trimmed := strings.TrimSuffix(path, "/")
		if len(trimmed) >= 3 && strings.EqualFold(trimmed[len(trimmed)-3:], "%2F") {
			trimmed = trimmed[:len(trimmed)-3]
		}
		if trimmed == path {
			return path
		}
		path = trimmed
	}
}
