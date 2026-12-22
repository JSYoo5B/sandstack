package network

import (
	"context"
	"net/http"
	"strings"
)

const jsonSuffix = ".json"

type jsonSuffixKey struct{}

// AcceptJSONSuffix routes a Networking path ending in .json as the path without it.
func AcceptJSONSuffix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, Path+"/") || !strings.HasSuffix(r.URL.Path, jsonSuffix) {
			next.ServeHTTP(w, r)
			return
		}
		stripped := r.WithContext(context.WithValue(r.Context(), jsonSuffixKey{}, true))
		target := *r.URL
		target.Path = strings.TrimSuffix(target.Path, jsonSuffix)
		target.RawPath = strings.TrimSuffix(target.RawPath, jsonSuffix)
		stripped.URL = &target
		next.ServeHTTP(w, stripped)
	})
}

func requestedSuffix(r *http.Request) string {
	if suffixed, _ := r.Context().Value(jsonSuffixKey{}).(bool); suffixed {
		return jsonSuffix
	}
	return ""
}
