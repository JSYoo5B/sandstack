package loadbalancer

import (
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
)

// unserved are Octavia's resources that this version leaves out.
var unserved = []string{
	"l7policies", "flavors", "flavorprofiles", "availabilityzones", "availabilityzoneprofiles",
	"amphorae", "octavia",
}

// refusedCollection describes how Pecan refuses a method on one of Octavia's
// controllers. Pecan reaches a controller that takes an ID without one and
// WSME then misses the argument. An ID after POST is taken for the body.
type refusedCollection struct {
	methods  string
	id       string
	argument string
	postType string
}

var refusedCollections = map[string]refusedCollection{
	"loadbalancers":  {"DELETE, GET, POST, PUT", "id", "load_balancer", "LoadBalancerRootPOST"},
	"listeners":      {"DELETE, GET, POST, PUT", "id", "listener_", "ListenerRootPOST"},
	"pools":          {"DELETE, GET, POST, PUT", "id", "pool_", "PoolRootPOST"},
	"members":        {"DELETE, GET, POST, PUT", "id", "member_", "MemberRootPOST"},
	"healthmonitors": {"DELETE, GET, POST, PUT", "id", "health_monitor_", "HealthMonitorRootPOST"},
	"quotas":         {"DELETE, GET, PUT", "project_id", "quotas", ""},
	"providers":      {"GET", "", "", ""},
}

// Unrouted answers requests that match no route or method.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/rest.py#L100-L176
func Unrouted(service *app.Service, newRequestID func() string) http.Handler {
	h := handler{service: service, newRequestID: newRequestID}
	return h.identify(acceptJSON(http.HandlerFunc(h.refuse)))
}

func (h handler) refuse(w http.ResponseWriter, r *http.Request) {
	path := strings.FieldsFunc(
		strings.TrimPrefix(r.URL.Path, CatalogPath), func(character rune) bool { return character == '/' })
	if len(path) == 0 || path[0] != "v2" && path[0] != "v2.0" {
		writeRoutingError(w, http.StatusNotFound, "Not Found", nil)
		return
	}
	path = path[1:]
	if len(path) > 0 && path[0] == "lbaas" {
		path = path[1:]
	}
	if len(path) > 2 && path[0] == "pools" && path[2] == "members" {
		if !h.service.HasPool(path[1]) {
			writePoolNotFound(w, path[1])
			return
		}
		path = path[2:]
	}
	notFound := func() { writeRoutingError(w, http.StatusNotFound, "Not Found", "") }
	notAllowed := func(methods string) {
		w.Header().Set("Allow", methods)
		writeRoutingError(w, http.StatusMethodNotAllowed, "Method Not Allowed", "")
	}
	if len(path) == 0 {
		notAllowed(http.MethodGet)
		return
	}
	collection, known := refusedCollections[path[0]]
	switch {
	case slices.Contains(unserved, path[0]), !known && r.Method == http.MethodGet:
		notFound()
	case !known:
		notAllowed(http.MethodGet)
	case len(path) == 3 && isView(path[0], path[2]):
		notAllowed(http.MethodGet)
	case len(path) > 2:
		notFound()
	case !slices.Contains(strings.Split(collection.methods, ", "), r.Method), collection.id == "":
		notAllowed(collection.methods)
	case len(path) == 1:
		writeFault(w, http.StatusBadRequest, `Missing argument: "`+collection.id+`"`)
	default:
		writeError(w, inputError(collection.argument, path[1], "unable to convert to "+collection.postType+
			". Error: Base.__init__() takes 1 positional argument but 2 were given"))
	}
}

// isView reports whether a path below a resource only answers GET.
func isView(collection, name string) bool {
	return slices.Contains(map[string][]string{
		"loadbalancers": {"status", "statuses", "stats"},
		"listeners":     {"stats"},
		"quotas":        {"default"},
	}[collection], name)
}
