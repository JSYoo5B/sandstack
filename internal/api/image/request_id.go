package image

import (
	"net/http"
	"strings"
)

// maxRequestIDLength is Glance's default max_request_id_length.
const maxRequestIDLength = 64

// responseRequestID is the client's own request ID, or a new one. Glance keeps
// a longer ID out of its context, so it never comes back.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/middleware/context.py
func responseRequestID(r *http.Request, newRequestID func() string) string {
	const prefix = "req-"
	received := r.Header.Get("X-Openstack-Request-Id")
	if received == "" || len(received) > maxRequestIDLength {
		return newRequestID()
	}
	if !strings.HasPrefix(received, prefix) {
		received = prefix + received
	}
	return received
}
