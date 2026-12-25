package network

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// registerCollectionMethods serves PUT, DELETE, and OPTIONS on collections.
// Neutron's extension router matches none of them, so its pecan collection
// controller serves them for extension resources too. Its policy hook looks up
// the resource of a PUT or DELETE, which has no ID, before the controller can
// refuse the method, and OPTIONS reaches the list without its query.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L111-L139
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L133-L152
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L90-L96
func (h handler) registerCollectionMethods(router chi.Router) {
	collections := []string{"networks", "subnets", "ports"}
	collections = append(collections, legacyCollections...)
	collections = slices.DeleteFunc(collections, func(name string) bool { return name == "qos/rule-types" })

	reads := map[string]http.Handler{}
	_ = chi.Walk(router, func(method, route string, read http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet {
			reads[route] = read
		}
		return nil
	})
	for _, name := range collections {
		collection := Path + "/" + name
		list := reads[collection]
		for route, show := range reads {
			id, found := strings.CutPrefix(route, collection+"/{")
			if !found || strings.Contains(id, "/") {
				continue
			}
			refuse := h.authenticated(showMissing(strings.TrimSuffix(id, "}"), show))
			router.Put(collection, refuse)
			router.Delete(collection, refuse)
			router.Options(collection, listUnqueried(list))
		}
	}
}

func readAs(r *http.Request, query url.Values) *http.Request {
	read := r.Clone(r.Context())
	read.Method = http.MethodGet
	read.URL.RawQuery = query.Encode()
	read.Body = http.NoBody
	return read
}

func listUnqueried(list http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := url.Values{}
		if _, core := corePattern(r); core {
			if fields, requested := webob.Query(r.URL.RawQuery)["fields"]; requested {
				query["fields"] = fields
			}
		}
		list.ServeHTTP(w, readAs(r, query))
	}
}

// showMissing answers as a show of the ID Python prints for none.
func showMissing(idParameter string, show http.Handler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		if r.Method == http.MethodPut && !checkCollectionUpdate(w, r) {
			return
		}
		chi.RouteContext(r.Context()).URLParams.Add(idParameter, "None")
		show.ServeHTTP(w, readAs(r, nil))
	}
}

// checkCollectionUpdate answers the bodies Neutron's body validation refuses
// before the lookup.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L30-L69
func checkCollectionUpdate(w http.ResponseWriter, r *http.Request) bool {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxCreateBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	if err != nil || len(data) == 0 || len(data) > maxCreateBody {
		return true
	}
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
		return false
	}
	if _, bulk := object[memberName(pattern)+"s"]; bulk {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Bulk operation not supported")
		return false
	}
	return true
}
