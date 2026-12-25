package loadbalancer

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
)

// unserved are Octavia's resources that this version leaves out.
var unserved = []string{"amphorae", "octavia"}

// refusedCollection describes how Pecan refuses a method on one of Octavia's
// controllers. Pecan reaches a controller that takes an ID without one and
// WSME then misses the argument. An ID after POST is taken for the body.
type refusedCollection struct {
	methods  string
	id       string
	argument string
	postType string
	// child is set for collections that only exist below a parent.
	child bool
	// deleted is the ID argument of DELETE where it has a name of its own.
	deleted string
}

// parents are the resources whose children have paths of their own.
var parents = []struct {
	collection, children, resource string
	exists                         func(*app.Service, string) bool
}{
	{"pools", "members", "Pool", (*app.Service).HasPool},
	{"l7policies", "rules", "L7Policy", (*app.Service).HasL7Policy},
}

var refusedCollections = map[string]refusedCollection{
	"loadbalancers":  {"DELETE, GET, POST, PUT", "id", "load_balancer", "LoadBalancerRootPOST", false, ""},
	"listeners":      {"DELETE, GET, POST, PUT", "id", "listener_", "ListenerRootPOST", false, ""},
	"pools":          {"DELETE, GET, POST, PUT", "id", "pool_", "PoolRootPOST", false, ""},
	"members":        {"DELETE, GET, POST, PUT", "id", "member_", "MemberRootPOST", true, ""},
	"healthmonitors": {"DELETE, GET, POST, PUT", "id", "health_monitor_", "HealthMonitorRootPOST", false, ""},
	"l7policies":     {"DELETE, GET, POST, PUT", "id", "l7policy_", "L7PolicyRootPOST", false, ""},
	"rules":          {"DELETE, GET, POST, PUT", "id", "rule_", "L7RuleRootPOST", true, ""},
	"quotas":         {"DELETE, GET, PUT", "project_id", "quotas", "", false, ""},
	"providers":      {"GET", "", "", "", false, ""},
	"flavors":        {"DELETE, GET, POST, PUT", "id", "flavor_", "FlavorRootPOST", false, "flavor_id"},
	"flavorprofiles": {
		"DELETE, GET, POST, PUT", "id", "flavor_profile_", "FlavorProfileRootPOST", false, "flavor_profile_id",
	},
	"availabilityzones": {
		"DELETE, GET, POST, PUT", "name", "availability_zone_", "AvailabilityZoneRootPOST", false,
		"availability_zone_name",
	},
	"availabilityzoneprofiles": {
		"DELETE, GET, POST, PUT", "id", "availability_zone_profile_", "AvailabilityZoneProfileRootPOST", false,
		"availability_zone_profile_id",
	},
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
	child := false
	if len(path) > 2 {
		for _, parent := range parents {
			if path[0] != parent.collection || path[2] != parent.children {
				continue
			}
			if !parent.exists(h.service, path[1]) {
				writeParentNotFound(w, parent.resource, path[1])
				return
			}
			path, child = path[2:], true
			break
		}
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
	known = known && child == collection.child
	var unknownArgument error
	if known && r.Method != http.MethodGet {
		unknownArgument = refuseUnknownArguments(r, "/"+path[0]+"/{id}")
	}
	switch {
	case slices.Contains(unserved, path[0]), !known && r.Method == http.MethodGet:
		notFound()
	case !known:
		notAllowed(http.MethodGet)
	case len(path) == 3 && isView(path[0], path[2]):
		notAllowed(http.MethodGet)
	case len(path) == 3 && r.Method == http.MethodPut && collection.id != "":
		writeError(w, unconvertible(updateArgument(path[0], collection), path[2], collection.putType()))
	case len(path) > 2:
		notFound()
	case !slices.Contains(strings.Split(collection.methods, ", "), r.Method), collection.id == "":
		notAllowed(collection.methods)
	case len(path) == 1 && unknownArgument != nil:
		writeError(w, unknownArgument)
	case len(path) == 1 && r.Method == http.MethodDelete && collection.deleted != "":
		writeFault(w, http.StatusBadRequest, `Missing argument: "`+collection.deleted+`"`)
	case len(path) == 1 && r.Method == http.MethodPut:
		writeRequestError(w, r, refusedUpdate(r, path[0], collection))
	case len(path) == 1:
		writeFault(w, http.StatusBadRequest, `Missing argument: "`+collection.id+`"`)
	default:
		writeError(w, unconvertible(collection.argument, path[1], collection.postType))
	}
}

// unconvertible refuses a path segment that Pecan passes in place of the body.
func unconvertible(argument, segment, bodyType string) error {
	return inputError(argument, segment, "unable to convert to "+bodyType+
		". Error: Base.__init__() takes 1 positional argument but 2 were given")
}

func (c refusedCollection) putType() string {
	switch c.postType {
	case "":
		return "QuotaRootPUT"
	case "PoolRootPOST":
		return "PoolRootPut"
	default:
		return strings.TrimSuffix(c.postType, "POST") + "PUT"
	}
}

func updateArgument(name string, collection refusedCollection) string {
	if updated, known := updatedBodies[name]; known {
		return updated.argument
	}
	return collection.argument
}

// updatedBodies are the bodies of the updates. WSME reads them before it misses
// the ID.
var updatedBodies = map[string]struct {
	argument, name string
	attributes     []attribute
}{
	"loadbalancers":  {"load_balancer", "loadbalancer", balancerUpdate},
	"listeners":      {"listener_", "listener", listenerUpdate},
	"pools":          {"pool_", "pool", poolUpdate},
	"healthmonitors": {"health_monitor_", "healthmonitor", monitorUpdate},
	"l7policies":     {"l7policy_", "l7policy", l7PolicyUpdate},
	"rules":          {"l7rule_", "rule", l7RuleUpdate},
	"quotas":         {"quotas", "quota", quotaUpdate},
}

// refusedUpdate is the answer to an update of a collection.
func refusedUpdate(r *http.Request, name string, collection refusedCollection) error {
	missingID := missingArgument(collection.id)
	updated, known := updatedBodies[name]
	if !known {
		return missingID
	}
	_, err := readObject(r, updated.argument, updated.name, updated.attributes)
	var empty *emptyWrapper
	if err == nil || errors.As(err, &empty) || err.Error() == missingArgument(updated.argument).Error() {
		return missingID
	}
	return err
}

// isView reports whether a path below a resource only answers GET.
func isView(collection, name string) bool {
	return slices.Contains(map[string][]string{
		"loadbalancers": {"status", "statuses", "stats"},
		"listeners":     {"stats"},
		"quotas":        {"default"},
		"providers":     {"flavor_capabilities", "availability_zone_capabilities"},
	}[collection], name)
}
