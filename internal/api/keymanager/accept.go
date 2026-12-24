package keymanager

import (
	"net/http"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// anyMedia marks the actions that Barbican opens to every media type.
var anyMedia = []string{"*/*"}

func acceptHeader(r *http.Request) string {
	return strings.Join(r.Header.Values("Accept"), ",")
}

// acceptable reports whether Pecan runs an action for the Accept header.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L467-L509
func acceptable(r *http.Request, offers []string) bool {
	if len(offers) == 0 {
		offers = jsonOnly
	}
	if hasJSONSuffix(r) {
		return offersJSON(offers)
	}
	accept := acceptHeader(r)
	if accept == "" || accept == "*/*" || slices.Equal(offers, anyMedia) {
		return true
	}
	return slices.ContainsFunc(offers, func(offer string) bool {
		return webob.Accepts(accept, offer) || strings.HasPrefix(accept, offer)
	})
}

// withCharset adds the charset that WebOb gives to text types without one.
// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/response.py#L904-L935
func withCharset(contentType string) string {
	if strings.HasPrefix(contentType, "text/") && !strings.Contains(contentType, "charset=") {
		return contentType + "; charset=UTF-8"
	}
	return contentType
}
