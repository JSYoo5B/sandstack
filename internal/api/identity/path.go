package identity

import (
	"net/http"
	"net/url"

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
