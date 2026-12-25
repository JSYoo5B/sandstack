package network

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

var projectOwnedResources = map[string]string{
	"/address-groups":                       "address_group",
	"/address-scopes":                       "address_scope",
	"/default-security-group-rules":         "default_security_group_rule",
	"/floatingips":                          "floatingip",
	"/floatingips/{}/port_forwardings":      "port_forwarding",
	"/networks":                             "network",
	"/ports":                                "port",
	"/ports/{}/bindings":                    "binding",
	"/qos/policies":                         "policy",
	"/rbac-policies":                        "rbac_policy",
	"/routers":                              "router",
	"/security-group-rules":                 "security_group_rule",
	"/security-groups":                      "security_group",
	"/security-groups-default-statefulness": "security_groups_default_statefulness",
	"/segments":                             "segment",
	"/subnetpools":                          "subnetpool",
	"/subnets":                              "subnet",
	"/trunks":                               "trunk",
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L239-L274
func refuseCreateWithoutProject(w http.ResponseWriter, r *http.Request) bool {
	pattern := routeParameter.ReplaceAllString(
		strings.TrimPrefix(chi.RouteContext(r.Context()).RoutePattern(), Path), "{}")
	resource, owned := projectOwnedResources[pattern]
	if !owned || r.Method != http.MethodPost {
		return false
	}
	data, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	if err != nil || !lacksProject(data, resource, strings.HasSuffix(strings.ReplaceAll(pattern, "-", "_"), "/"+resource+"s")) {
		return false
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest",
		"Running without keystone AuthN requires that project_id is specified")
	return true
}

func lacksProject(data []byte, resource string, takesBulk bool) bool {
	var body map[string]json.RawMessage
	if json.Unmarshal(data, &body) != nil {
		return false
	}
	items := []json.RawMessage{body[resource]}
	if bulk, found := body[resource+"s"]; found && takesBulk {
		if json.Unmarshal(bulk, &items) != nil {
			return false
		}
	}
	for _, item := range items {
		var fields map[string]json.RawMessage
		if json.Unmarshal(item, &fields) != nil || fields == nil {
			return false
		}
		if wrapped, found := fields[resource]; found {
			fields = nil
			if json.Unmarshal(wrapped, &fields) != nil || fields == nil {
				return false
			}
		}
		project, hasProject := fields["project_id"]
		tenant, hasTenant := fields["tenant_id"]
		if !hasProject && !hasTenant {
			return true
		}
		if hasProject && string(project) != "null" || hasTenant && string(tenant) != "null" {
			return false
		}
	}
	return false
}
