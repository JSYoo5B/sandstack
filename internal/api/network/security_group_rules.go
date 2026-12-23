package network

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

type securityGroupRuleResponse struct {
	Rule securityGroupRuleBody `json:"security_group_rule"`
}

var securityGroupRuleFilters = []string{
	"id", "revision_number", "security_group_id", "remote_group_id", "remote_address_group_id", "remote_ip_prefix",
	"port_range_min", "port_range_max", "protocol", "description", "direction", "ethertype", "project_id", "tenant_id",
	"belongs_to_default_sg", "normalized_cidr",
}

func (h handler) listSecurityGroupRules(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The security group rule list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, securityGroupRuleFilters...) {
		return
	}
	var prefixes []netip.Prefix
	for _, value := range query["remote_ip_prefix"] {
		prefix, fault := parseRemoteIPFilter(value)
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		prefixes = append(prefixes, prefix)
	}
	portRanges := map[string][]int{}
	for _, field := range []string{"port_range_min", "port_range_max"} {
		for _, value := range query[field] {
			port, fault := parseRulePortFilter(value)
			if fault != nil {
				writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
				return
			}
			portRanges[field] = append(portRanges[field], port)
		}
	}
	var protocols []string
	for _, value := range query["protocol"] {
		protocol, fault := parseRuleProtocolFilter(value)
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		protocols = append(protocols, protocol)
	}
	var etherTypes []string
	for _, value := range query["ethertype"] {
		etherType := canonicalRuleEtherType(value)
		if etherType == "" {
			writeError(w, http.StatusBadRequest, "SecurityGroupRuleInvalidEtherType", "The rule ethertype must be IPv4 or IPv6.")
			return
		}
		etherTypes = append(etherTypes, etherType)
	}
	if _, err := parseNativeBooleanFilters(query["belongs_to_default_sg"]); err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	options, ok := parseLegacyListOptions(w, query, securityGroupRuleSortKeys...)
	if !ok {
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	page, err := h.service.ListSecurityGroupRulesPage(projectID, app.SecurityGroupRuleFilter{
		IDs:            query["id"],
		GroupIDs:       query["security_group_id"],
		RemoteGroupIDs: query["remote_group_id"],

		RemoteAddressGroupIDs: query["remote_address_group_id"],

		RemoteIPPrefixes:  prefixes,
		PortRangeMinimums: portRanges["port_range_min"],
		PortRangeMaximums: portRanges["port_range_max"],
		Protocols:         protocols,
		Descriptions:      query["description"],
		Revisions:         parseRevisionFilter(query),
		Directions:        query["direction"],
		EtherTypes:        etherTypes,
		ProjectIDs:        query["project_id"],
		TenantIDs:         query["tenant_id"],
		// Neutron restricts only an unfiltered list to the project's groups and
		// leaves the rest to its response policy.
		// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L1062-L1079
		AllProjects: caller.global || slices.ContainsFunc(securityGroupRuleFilters, query.Has),
	}, options)
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to list the security group rules.")
		return
	}
	items := make([]any, 0, len(page.Items))
	var shown []string
	for _, detail := range page.Items {
		target, _ := h.service.SecurityGroupRuleTarget(detail.Rule.ID)
		if caller.allowed("get_security_group_rule", target) {
			shown = append(shown, detail.Rule.ID)
			items = append(items, selectFields(describeStandaloneSecurityGroupRule(detail), fields))
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Rules []any      `json:"security_group_rules"`
		Links []pageLink `json:"security_group_rules_links,omitempty"`
	}{
		Rules: items,
		Links: h.shownLinks(r, Path+"/security-group-rules", shown),
	})
}

func canonicalRuleEtherType(value string) string {
	switch strings.ToLower(value) {
	case "ipv4":
		return "IPv4"
	case "ipv6":
		return "IPv6"
	default:
		return ""
	}
}

func (h handler) showSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupRuleTarget(pathParam(r, "ruleID"))
	detail, err := h.service.GetSecurityGroupRule(caller.acting(projectID, target, found), pathParam(r, "ruleID"))
	switch {
	case errors.Is(err, app.ErrSecurityGroupRuleForbidden):
		writeError(w, http.StatusNotFound, "HTTPNotFound", "The resource could not be found.")
	case errors.Is(err, app.ErrSecurityGroupRuleNotFound):
		writeSecurityGroupRuleNotFound(w, pathParam(r, "ruleID"))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to read the security group rule.")
	case !caller.authorizeShow(w, "get_security_group_rule", target):
	default:
		writeJSON(w, http.StatusOK, struct {
			Rule any `json:"security_group_rule"`
		}{Rule: selectFields(describeStandaloneSecurityGroupRule(detail), requestedFields(r.URL.Query()))})
	}
}

func describeStandaloneSecurityGroupRule(detail app.SecurityGroupRuleDetail) securityGroupRuleBody {
	body := describeSecurityGroupRule(detail.Rule, detail.GroupID, detail.ProjectID)
	body.BelongsToDefault = &detail.BelongsToDefault
	return body
}
