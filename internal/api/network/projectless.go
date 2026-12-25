package network

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

var routeParameter = regexp.MustCompile(`\{[^}]*\}`)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/model_query.py#L134-L156
func (h handler) projectOfUnscoped(token string) string {
	context, err := h.tokenContext(token)
	if err != nil || context.System || context.DomainID != "" {
		return ""
	}
	return app.NoProject
}

var projectlessCollections = map[string]string{
	"/address-groups":                            "address_groups",
	"/address-scopes":                            "address_scopes",
	"/agents":                                    "agents",
	"/auto-allocated-topology":                   "",
	"/availability_zones":                        "availability_zones",
	"/default-security-group-rules":              "default_security_group_rules",
	"/flavors":                                   "flavors",
	"/floatingip_pools":                          "floatingip_pools",
	"/floatingips":                               "floatingips",
	"/floatingips/{}/port_forwardings":           "port_forwardings",
	"/network-ip-availabilities":                 "network_ip_availabilities",
	"/networks":                                  "networks",
	"/ports":                                     "ports",
	"/qos/policies":                              "policies",
	"/qos/policies/{}/bandwidth_limit_rules":     "bandwidth_limit_rules",
	"/qos/policies/{}/dscp_marking_rules":        "dscp_marking_rules",
	"/qos/policies/{}/minimum_bandwidth_rules":   "minimum_bandwidth_rules",
	"/qos/policies/{}/minimum_packet_rate_rules": "minimum_packet_rate_rules",
	"/qos/rule-types":                            "rule_types",
	"/rbac-policies":                             "rbac_policies",
	"/routers":                                   "routers",
	"/security-group-rules":                      "security_group_rules",
	"/security-groups":                           "security_groups",
	"/segments":                                  "segments",
	"/service-providers":                         "service_providers",
	"/service_profiles":                          "service_profiles",
	"/subnetpools":                               "subnetpools",
	"/subnets":                                   "subnets",
	"/trunks":                                    "trunks",
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/policy_enforcement.py#L154-L221
func (h handler) answerWithoutProject(w http.ResponseWriter, r *http.Request) bool {
	pattern := routeParameter.ReplaceAllString(
		strings.TrimPrefix(chi.RouteContext(r.Context()).RoutePattern(), Path), "{}")
	collection, listed := projectlessCollections[pattern]
	parent, trailing := strings.CutSuffix(pattern, "/{}")
	_, known := projectlessCollections[parent]
	isItem := trailing && known
	if !listed && !isItem {
		return false
	}
	if caller := h.policyCaller(r).credentials; !caller.System && caller.DomainID == "" {
		return false
	}
	switch {
	case r.Method == http.MethodGet && listed && collection != "":
		writeJSON(w, http.StatusOK, map[string][]any{collection: {}})
	case (r.Method == http.MethodGet || r.Method == http.MethodDelete) && isItem:
		writeResourceNotFound(w)
	default:
		return false
	}
	return true
}
