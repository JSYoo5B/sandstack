package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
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
		"address-groups", "subnetpools", "rbac-policies",
	}
	for _, kind := range qosRuleKinds {
		collections = append(collections, "qos/policies/{policyID}/"+kind.collection())
	}
	return collections
}()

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

// checkLegacyBody answers the request bodies Neutron's extension resources
// refuse before their handlers read them.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L65-L98
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L619-L630
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L752
func checkLegacyBody(w http.ResponseWriter, r *http.Request) bool {
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	route := classifyRoute(pattern)
	if route == otherRoute {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxCreateBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	if err != nil || len(data) > maxCreateBody || !jsonContent(r, data) {
		return true
	}
	if len(data) > 0 && !json.Valid(data) {
		writeError(w, http.StatusBadRequest, "MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
		return false
	}
	var body any
	if len(data) > 0 && json.Unmarshal(data, &body) != nil {
		return true
	}
	switch {
	case r.Method == http.MethodPost && route == legacyCollectionRoute:
		return checkCreateBody(w, body) && checkRootKey(w, memberName(pattern), body)
	case r.Method == http.MethodPut && route == legacyMemberRoute:
		collection, _, _ := cutLast(pattern)
		return checkUpdateBody(w, data, body) && checkRootKey(w, memberName(collection), body)
	}
	return true
}

func jsonContent(r *http.Request, data []byte) bool {
	contentType := r.Header.Get("Content-Type")
	if len(data) == 0 || contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "application/json"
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
	if stem, ok := strings.CutSuffix(last, "ies"); ok {
		last = stem + "y"
	}
	return strings.ReplaceAll(strings.TrimSuffix(last, "s"), "-", "_")
}

// checkRootKey leaves a body with the collection key to the bulk checks.
func checkRootKey(w http.ResponseWriter, member string, body any) bool {
	object, _ := body.(map[string]any)
	if _, bulk := object[member+"s"]; bulk || object[member] != nil {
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
