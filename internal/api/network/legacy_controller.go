package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Neutron serves these collections through the extension router, not through
// the pecan controllers of networks, subnets and ports.
var legacyCollections = func() []string {
	collections := []string{
		"routers", "floatingips", "floatingips/{floatingIPID}/port_forwardings", "security-groups",
		"security-group-rules", "qos/rule-types", "qos/policies", "trunks", "agents", "address-scopes",
		"address-groups", "subnetpools", "rbac-policies", "segments",
		"flavors", "flavors/{flavorID}/service_profiles", "service_profiles", defaultRuleCollection,
		defaultStatefulnessCollection, "ports/{portID}/bindings",
	}
	for _, kind := range qosRuleKinds {
		collections = append(collections, "qos/policies/{policyID}/"+kind.collection())
	}
	return collections
}()

// Neutron registers these collections without allow_bulk.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3.py#L34-L41
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/segment.py#L31-L41
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/portbindings_extended.py#L57-L66
var singleCreateCollections = []string{
	"routers", "floatingips", "trunks", "agents", "subnetpools", "segments", "flavors", "service_profiles",
	defaultRuleCollection, defaultStatefulnessCollection, "ports/{portID}/bindings",
}

type legacyRoute int

const (
	otherRoute legacyRoute = iota
	legacyCollectionRoute
	legacyMemberRoute
	legacyActionRoute
)

func classifyRoute(pattern string) legacyRoute {
	path, ok := strings.CutPrefix(pattern, Path+"/")
	if !ok {
		return otherRoute
	}
	if slices.Contains(legacyCollections, path) {
		return legacyCollectionRoute
	}
	parent, last, ok := cutLast(path)
	if !ok {
		return otherRoute
	}
	if strings.HasPrefix(last, "{") {
		if slices.Contains(legacyCollections, parent) {
			return legacyMemberRoute
		}
		return otherRoute
	}
	if owner, id, ok := cutLast(parent); ok && strings.HasPrefix(id, "{") && slices.Contains(legacyCollections, owner) {
		return legacyActionRoute
	}
	return otherRoute
}

func cutLast(path string) (string, string, bool) {
	index := strings.LastIndex(path, "/")
	if index < 0 {
		return "", path, false
	}
	return path[:index], path[index+1:], true
}

// extensionRoute reports whether Neutron's extension router serves the request.
// It matches no PUT, DELETE, or OPTIONS on a collection, which then reach the
// pecan controllers, and serves the extension documents without this wrapper.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L185-L189
func extensionRoute(method, pattern string) bool {
	if _, core := classifyCoreRoute(pattern); core || pattern == Path+"/" ||
		strings.HasPrefix(pattern, Path+"/extensions") {
		return false
	}
	return classifyRoute(pattern) != legacyCollectionRoute || method == http.MethodGet || method == http.MethodPost
}

// readsQuery is false for the tag, quota, and agent scheduler controllers, which
// take only the path.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L205-L222
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/quotasv2.py#L82-L124
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/dhcpagentscheduler.py#L36-L76
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3agentscheduler.py#L44-L117
func readsQuery(r *http.Request) bool {
	path := strings.TrimPrefix(chi.RouteContext(r.Context()).RoutePattern(), Path+"/")
	if path == "quotas" || strings.HasPrefix(path, "quotas/") {
		return false
	}
	last := path[strings.LastIndex(path, "/")+1:]
	return !slices.Contains([]string{"tags", "{tag}", "dhcp-networks", "dhcp-agents", "l3-routers", "l3-agents"}, last)
}

// checkLegacyRequest answers what Neutron's extension resources refuse before
// their handlers run: a body that is not JSON, then the If-Match header, then
// the shape of the body.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L65-L98
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L619-L630
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L752
func checkLegacyRequest(w http.ResponseWriter, r *http.Request) bool {
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	if !extensionRoute(r.Method, pattern) {
		return true
	}
	route := classifyRoute(pattern)
	data, err := io.ReadAll(io.LimitReader(r.Body, maxCreateBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	if err != nil || len(data) > maxCreateBody {
		return true
	}
	if len(data) > 0 && !json.Valid(data) {
		writeError(w, http.StatusBadRequest, "MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
		return false
	}
	if !checkRevisionHeader(w, r) {
		return false
	}
	var body any
	if len(data) > 0 && json.Unmarshal(data, &body) != nil {
		return true
	}
	switch {
	case r.Method == http.MethodPost && route == legacyCollectionRoute:
		return checkCreateBody(w, body) && checkRootKey(w, pattern, body)
	case r.Method == http.MethodPut && route == legacyMemberRoute:
		collection, _, _ := cutLast(pattern)
		return checkUpdateBody(w, data, body) && checkRootKey(w, collection, body)
	}
	return true
}

func checkCreateBody(w http.ResponseWriter, body any) bool {
	if emptyValue(body) {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Resource body required")
		return false
	}
	if _, object := body.(map[string]any); !object {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
		return false
	}
	return true
}

// memberName is the request body key of one resource of the collection.
func memberName(collection string) string {
	_, last, _ := cutLast(collection)
	if last == defaultStatefulnessCollection {
		return defaultStatefulnessResource
	}
	if stem, ok := strings.CutSuffix(last, "ies"); ok {
		last = stem + "y"
	}
	return strings.ReplaceAll(strings.TrimSuffix(last, "s"), "-", "_")
}

// checkRootKey leaves the collection key to the bulk checks of the collections
// that allow it.
func checkRootKey(w http.ResponseWriter, collection string, body any) bool {
	member := memberName(collection)
	object, _ := body.(map[string]any)
	_, bulk := object[member+"s"]
	if bulk && slices.Contains(singleCreateCollections, strings.TrimPrefix(collection, Path+"/")) {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Bulk operation not supported")
		return false
	}
	if bulk || object[member] != nil {
		return true
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Unable to find '"+member+"' in request body")
	return false
}

func checkUpdateBody(w http.ResponseWriter, data []byte, body any) bool {
	switch value := body.(type) {
	case map[string]any:
		if len(value) > 0 {
			return true
		}
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Resource body required")
	case []any:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	default:
		writeError(w, http.StatusBadRequest, "BadRequest",
			fmt.Sprintf("Bad body request: Invalid format: %s.", pythonBytes(data)))
	}
	return false
}

func emptyValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case bool:
		return !value
	case float64:
		return value == 0
	case string:
		return value == ""
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return false
}

// pythonBytes writes data as Python prints a bytes object.
func pythonBytes(data []byte) string {
	quote := byte('\'')
	if bytes.IndexByte(data, '\'') >= 0 && bytes.IndexByte(data, '"') < 0 {
		quote = '"'
	}
	var text strings.Builder
	text.WriteByte('b')
	text.WriteByte(quote)
	for _, char := range data {
		switch {
		case char == quote || char == '\\':
			text.WriteByte('\\')
			text.WriteByte(char)
		case char == '\t':
			text.WriteString(`\t`)
		case char == '\n':
			text.WriteString(`\n`)
		case char == '\r':
			text.WriteString(`\r`)
		case char < ' ' || char >= 0x7f:
			fmt.Fprintf(&text, `\x%02x`, char)
		default:
			text.WriteByte(char)
		}
	}
	text.WriteByte(quote)
	return text.String()
}
