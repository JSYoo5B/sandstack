package keymanager

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

const jsonSuffix = ".json"

type jsonSuffixKey struct{}

// AcceptJSONSuffix routes a path that ends in .json as the path without it.
// The suffix selects the media type in place of the Accept header.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L434-L448
func AcceptJSONSuffix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, suffixed := cutJSONSuffix(r.URL.Path)
		if !suffixed || !strings.HasPrefix(r.URL.Path, v1Path+"/") {
			next.ServeHTTP(w, r)
			return
		}
		target := *r.URL
		target.Path = path
		if target.RawPath != "" {
			if target.RawPath, suffixed = cutJSONSuffix(target.RawPath); !suffixed {
				next.ServeHTTP(w, r)
				return
			}
		}
		stripped := r.WithContext(context.WithValue(r.Context(), jsonSuffixKey{}, true))
		stripped.URL = &target
		next.ServeHTTP(w, stripped)
	})
}

// cutJSONSuffix keeps trailing slashes. A segment that is only the suffix has
// no extension.
func cutJSONSuffix(path string) (string, bool) {
	trimmed := strings.TrimRight(path, "/")
	start := len(trimmed) - len(jsonSuffix)
	if start < 1 || !strings.EqualFold(trimmed[start:], jsonSuffix) || strings.HasSuffix(trimmed[:start], "/") {
		return path, false
	}
	return trimmed[:start] + path[len(trimmed):], true
}

func hasJSONSuffix(r *http.Request) bool {
	suffixed, _ := r.Context().Value(jsonSuffixKey{}).(bool)
	return suffixed
}

// refuseMedia is the answer to a request that acceptable rejects.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L511-L524
func refuseMedia(r *http.Request) error {
	if hasJSONSuffix(r) {
		return undescribed(http.StatusNotFound)
	}
	return undescribed(http.StatusNotAcceptable)
}

func offersJSON(offers []string) bool {
	return slices.Equal(offers, anyMedia) || slices.Contains(offers, "application/json")
}
