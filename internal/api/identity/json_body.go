package identity

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type checkedJSONBodyKey struct{}

// PreprocessRequests applies Keystone's headers and global JSON body check,
// including requests that will later produce 404 or 405. Install it on the
// Identity router before registering routes, inside state and journal guards.
// Source: keystone/server/flask/request_processing/json_body.py at
// f6ee80e153b7309b04bca598846431fe9c4a7249.
func PreprocessRequests(routes chi.Routes, newRequestID func() string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return keystoneResponseHeaders(newRequestID)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, identityPath+"/OS-OAUTH2/") {
				next.ServeHTTP(w, r)
				return
			}
			body, data, message := readIdentityJSONObject(w, r)
			if message != "" {
				// Routing has not run yet. Preserve journal coverage of early
				// errors without dispatching a handler or taking another lock.
				matched := chi.NewRouteContext()
				routingPath := r.URL.RawPath
				if routingPath == "" {
					routingPath = r.URL.Path
				}
				if route := chi.RouteContext(r.Context()); route != nil && route.RoutePath != "" {
					routingPath = route.RoutePath
				}
				if routes.Match(matched, r.Method, routingPath) {
					if route := chi.RouteContext(r.Context()); route != nil {
						route.RoutePatterns = []string{matched.RoutePattern()}
					}
				}
				writeJSON(w, r, http.StatusBadRequest, errorResponse{Error: errorDetail{
					Code: http.StatusBadRequest, Title: http.StatusText(http.StatusBadRequest), Message: message,
				}})
				return
			}
			if r.Body != nil {
				_ = r.Body.Close()
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
			r = r.WithContext(context.WithValue(r.Context(), checkedJSONBodyKey{}, body))
			next.ServeHTTP(w, r)
		}))
	}
}

// Nonempty bodies must decode to an object before policy or route dispatch.
// Empty bodies skip both MIME and JSON validation. Existing handlers decide
// whether a body is required for their operation.
func readIdentityJSONObject(w http.ResponseWriter, r *http.Request) (*object, []byte, string) {
	if r.Body == nil {
		return &object{values: map[string]any{}}, nil, ""
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return nil, nil, malformedJSONMessage
	}
	if len(data) == 0 {
		return &object{values: map[string]any{}}, data, ""
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		// Werkzeug determines is_json from the MIME value independently of
		// malformed or unknown parameters, which do not change that value.
		mediaType, _, _ := strings.Cut(contentType, ";")
		mediaType = strings.ToLower(pythontext.TrimSpace(mediaType))
		if mediaType != "application/json" &&
			!(strings.HasPrefix(mediaType, "application/") && strings.HasSuffix(mediaType, "+json")) {
			return nil, nil, "Expecting to find application/json in Content-Type header." + clientErrorSuffix
		}
	}
	data, err = decodeIdentityJSONBytes(data)
	if err != nil {
		return nil, nil, malformedJSONMessage
	}
	decoded, err := decodeOrdered(data)
	if err != nil {
		return nil, nil, malformedJSONMessage
	}
	body, ok := decoded.(*object)
	if !ok {
		return nil, nil, malformedJSONMessage
	}
	return body, data, ""
}
