// Package healthcheck serves oslo.middleware's Healthcheck application.
package healthcheck

import (
	"io"
	"net/http"
	"strings"
)

type Service struct {
	Mount string
	// Reasons holds one entry for each backend the service configures.
	Reasons []string
	// RequestID is set when the service's pipeline adds a request ID.
	RequestID func() string
}

// Mount serves each service's health check, including every path below it.
func Mount(next http.Handler, services ...Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, service := range services {
			if rest, ok := strings.CutPrefix(r.URL.Path, service.Mount); ok && (rest == "" || rest[0] == '/') {
				service.serve(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s Service) serve(w http.ResponseWriter, r *http.Request) {
	if s.RequestID != nil {
		w.Header().Set("X-Openstack-Request-Id", s.RequestID())
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var contentType, body string
	switch negotiate(strings.Join(r.Header.Values("Accept"), ",")) {
	case textHTML:
		contentType, body = textHTML+"; charset=UTF-8", htmlBody(s.Reasons)
	case applicationJSON:
		contentType, body = applicationJSON, jsonBody(s.Reasons)
	default:
		contentType, body = textPlain+"; charset=UTF-8", strings.Join(s.Reasons, "\n")
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}
