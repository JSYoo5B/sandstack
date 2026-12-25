package network

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type coreRoute struct {
	member     string
	collection string
	item       bool
}

// Neutron serves networks, subnets, and ports through pecan controllers, whose
// hooks read request bodies and fields differently from the extension router.
func classifyCoreRoute(pattern string) (coreRoute, bool) {
	path, ok := strings.CutPrefix(pattern, Path+"/")
	if !ok {
		return coreRoute{}, false
	}
	collection, rest, item := strings.Cut(path, "/")
	if item && (!strings.HasPrefix(rest, "{") || strings.Contains(rest, "/")) {
		return coreRoute{}, false
	}
	if !slices.Contains([]string{"networks", "subnets", "ports"}, collection) {
		return coreRoute{}, false
	}
	return coreRoute{member: strings.TrimSuffix(collection, "s"), collection: collection, item: item}, true
}

// checkCoreBody answers the request bodies Neutron's pecan hooks refuse.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L30-L69
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L757
func checkCoreBody(w http.ResponseWriter, r *http.Request, route coreRoute) bool {
	create := r.Method == http.MethodPost && !route.item
	if !create && (r.Method != http.MethodPut || !route.item) {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxCreateBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	if err != nil || len(data) > maxCreateBody {
		return true
	}
	refuse := func(message string) bool {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", message)
		return false
	}
	missing := "Unable to find '" + route.member + "' in request body"
	if len(data) == 0 {
		return refuse(missing)
	}
	var object map[string]json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &object) != nil || object == nil {
		return refuse("Body contains invalid data")
	}
	if _, bulk := object[route.collection]; bulk {
		if create {
			return true
		}
		return refuse("Bulk operation not supported")
	}
	value, found := object[route.member]
	switch {
	case !found || string(value) == "null":
		return refuse(missing)
	case value[0] != '{':
		return refuse("Object '" + route.member + "' contains invalid data")
	}
	return true
}

type bufferedResponse struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (b *bufferedResponse) WriteHeader(status int) { b.status = status }

func (b *bufferedResponse) Write(data []byte) (int, error) { return b.body.Write(data) }

// filterUserFields keeps only the attributes named by any fields parameter,
// including an empty one, in a successful core resource response. The returned
// function sends the response.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/userfilters.py#L17-L51
func filterUserFields(w http.ResponseWriter, r *http.Request, route coreRoute) (http.ResponseWriter, func()) {
	fields, requested := webob.Query(r.URL.RawQuery)["fields"]
	if !requested {
		return w, func() {}
	}
	buffered := &bufferedResponse{ResponseWriter: w, status: http.StatusOK}
	return buffered, func() {
		data := buffered.body.Bytes()
		var body map[string]json.RawMessage
		if buffered.status < http.StatusBadRequest && json.Unmarshal(data, &body) == nil {
			if value, found := body[route.member]; found {
				body[route.member] = keepFields(value, fields)
			}
			if value, found := body[route.collection]; found {
				var items []json.RawMessage
				if json.Unmarshal(value, &items) == nil {
					for i, item := range items {
						items[i] = keepFields(item, fields)
					}
					body[route.collection], _ = json.Marshal(items)
				}
			}
			if filtered, err := json.Marshal(body); err == nil {
				data = append(filtered, '\n')
			}
		}
		w.WriteHeader(buffered.status)
		_, _ = w.Write(data)
	}
}

func keepFields(item json.RawMessage, fields []string) json.RawMessage {
	var attributes map[string]json.RawMessage
	if json.Unmarshal(item, &attributes) != nil {
		return item
	}
	for name := range attributes {
		if !slices.Contains(fields, name) {
			delete(attributes, name)
		}
	}
	filtered, err := json.Marshal(attributes)
	if err != nil {
		return item
	}
	return filtered
}

func corePattern(r *http.Request) (coreRoute, bool) {
	return classifyCoreRoute(chi.RouteContext(r.Context()).RoutePattern())
}
