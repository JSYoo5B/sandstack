package network

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	defaultRuleResource   = "default_security_group_rule"
	defaultRuleCollection = "default-security-group-rules"
)

// The revision and timestamp extensions declare their attributes for every model
// with standard attributes, although Neutron never shows them for a template.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models/securitygroup_default_rules.py#L22-L47
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/stdattrs_common.py#L20-L31
var defaultRuleAttributes = []string{
	"id", "description", "remote_group_id", "remote_address_group_id", "direction", "protocol", "port_range_min",
	"port_range_max", "ethertype", "remote_ip_prefix", "used_in_default_sg", "used_in_non_default_sg",
	"project_id", "tenant_id", "revision_number", "created_at", "updated_at",
}

type defaultRuleBody struct {
	ID                   string  `json:"id"`
	Description          string  `json:"description"`
	RemoteGroupID        *string `json:"remote_group_id"`
	RemoteAddressGroupID *string `json:"remote_address_group_id"`
	Direction            string  `json:"direction"`
	Protocol             *string `json:"protocol"`
	PortRangeMin         *int    `json:"port_range_min"`
	PortRangeMax         *int    `json:"port_range_max"`
	EtherType            string  `json:"ethertype"`
	RemoteIPPrefix       *string `json:"remote_ip_prefix"`
	UsedInDefault        bool    `json:"used_in_default_sg"`
	UsedInNonDefault     bool    `json:"used_in_non_default_sg"`
}

func describeDefaultRule(template domain.SecurityGroupDefaultRule) defaultRuleBody {
	optional := func(text string) *string {
		if text == "" {
			return nil
		}
		return &text
	}
	rule := template.Rule
	var prefix string
	if rule.RemoteIPPrefix.IsValid() {
		prefix = rule.RemoteIPPrefix.String()
	}
	return defaultRuleBody{
		ID: rule.ID, Description: rule.Description, Direction: rule.Direction, EtherType: rule.EtherType,
		RemoteGroupID: optional(rule.RemoteGroupID), RemoteAddressGroupID: optional(rule.RemoteAddressGroupID),
		Protocol: optional(rule.Protocol), PortRangeMin: rule.PortRangeMin, PortRangeMax: rule.PortRangeMax,
		RemoteIPPrefix: optional(prefix),
		UsedInDefault:  template.UsedInDefault, UsedInNonDefault: template.UsedInNonDefault,
	}
}

func (h handler) registerDefaultSecurityGroupRules(router chi.Router) {
	router.Get(Path+"/"+defaultRuleCollection, h.withProject(h.listDefaultRules))
	router.Post(Path+"/default-security-group-rules", h.withProject(h.createDefaultRule))
	router.Get(Path+"/default-security-group-rules/{ruleID}", h.withProject(h.showDefaultRule))
	router.Put(Path+"/default-security-group-rules/{ruleID}", h.withProject(h.updateDefaultRule))
	router.Delete(Path+"/default-security-group-rules/{ruleID}", h.withProject(h.deleteDefaultRule))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/security_groups_default_rules.py#L60-L137
func parseCreateDefaultRule(data []byte) (domain.SecurityGroupDefaultRule, *neutronError) {
	var template domain.SecurityGroupDefaultRule
	attributes, requestFault := readResourceAttributes(data, defaultRuleResource, defaultRuleAttributes)
	if requestFault != nil {
		return template, ruleRequestError(requestFault)
	}
	ownership, requestFault := attributes.ownership()
	if requestFault == nil {
		requestFault = ownership.checkValue()
	}
	if requestFault != nil {
		return template, ruleRequestError(requestFault)
	}
	for _, field := range []string{"id", "revision_number", "created_at", "updated_at"} {
		if attributes.has(field) {
			return template, ruleRequestError(badResourceRequest("Attribute '%s' not allowed in POST", field))
		}
	}
	if requestFault := attributes.require("direction", "used_in_default_sg", "used_in_non_default_sg"); requestFault != nil {
		return template, ruleRequestError(requestFault)
	}
	rule := &template.Rule
	if value, found := attributes.fields["description"]; found {
		description, err := parseDescription(value)
		if err != nil {
			return template, &neutronError{Type: "HTTPBadRequest", Message: err.Error()}
		}
		rule.Description = *description
	}
	rule.RemoteGroupID = optionalRuleText(attributes.fields["remote_group_id"])
	rule.RemoteAddressGroupID = optionalRuleText(attributes.fields["remote_address_group_id"])
	direction := attributes.fields["direction"]
	rule.Direction = pythonText(direction)
	if rule.Direction != "ingress" && rule.Direction != "egress" {
		return template, ruleRequestError(invalidAttribute("direction", rule.Direction+" is not in valid_values"))
	}
	protocol, fault := parseRuleProtocol(attributes.fields["protocol"])
	if fault != nil {
		return template, fault
	}
	minimum, fault := parseRulePort(attributes.fields["port_range_min"])
	if fault != nil {
		return template, fault
	}
	maximum, fault := parseRulePort(attributes.fields["port_range_max"])
	if fault != nil {
		return template, fault
	}
	if rule.EtherType, fault = parseRuleEtherType(attributes.fields["ethertype"]); fault != nil {
		return template, fault
	}
	if rule.RemoteIPPrefix, fault = parseRulePrefix(attributes.fields["remote_ip_prefix"]); fault != nil {
		return template, fault
	}
	var usedInDefault, usedInNonDefault *bool
	if requestFault := attributes.boolean("used_in_default_sg", &usedInDefault); requestFault != nil {
		return template, ruleRequestError(requestFault)
	}
	if requestFault := attributes.boolean("used_in_non_default_sg", &usedInNonDefault); requestFault != nil {
		return template, ruleRequestError(requestFault)
	}
	template.UsedInDefault, template.UsedInNonDefault = *usedInDefault, *usedInNonDefault
	rule.Protocol = canonicalRuleProtocol(protocol, rule.EtherType)
	return template, checkSecurityGroupRule(rule, minimum, maximum)
}

func (h handler) createDefaultRule(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "default security group rule")
	if !ok {
		return
	}
	template, fault := parseCreateDefaultRule(data)
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	if !h.policyCaller(r).authorizeCreate(w, "create_default_security_group_rule", nil, policy.Target{}) {
		return
	}
	created, err := h.service.CreateDefaultSecurityGroupRule(template)
	var existing *app.DefaultSecurityGroupRuleExistsError
	switch {
	case errors.As(err, &existing):
		writeError(w, http.StatusConflict, "DefaultSecurityGroupRuleExists",
			fmt.Sprintf("Default Security group rule already exists. Rule id is %s.", existing.RuleID))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	default:
		writeJSON(w, http.StatusCreated, map[string]defaultRuleBody{defaultRuleResource: describeDefaultRule(created)})
	}
}

// Neutron validates the body, looks up the rule, and enforces its default
// policy before finding that the plugin cannot update a template.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L632-L692
func (h handler) updateDefaultRule(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "default security group rule")
	if !ok {
		return
	}
	if fault := checkDefaultRuleUpdate(data); fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	id := pathParam(r, "ruleID")
	if _, err := h.service.GetDefaultSecurityGroupRule(id); err != nil {
		writeDefaultRuleNotFound(w, id)
		return
	}
	if !h.policyCaller(r).authorizeChange(w, "update_default_security_group_rule",
		"get_default_security_group_rule", nil, policy.Target{}) {
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
}

// checkDefaultRuleUpdate refuses every attribute, as no attribute of a
// template accepts an update.
func checkDefaultRuleUpdate(data []byte) *neutronError {
	refuse := func(message string) *neutronError {
		return &neutronError{Type: "HTTPBadRequest", Message: message}
	}
	body, err := readObject(data)
	if err != nil {
		return refuse("Body contains invalid data")
	}
	attributes, names, err := readOrderedObject(body[defaultRuleResource])
	if err != nil || attributes == nil {
		return refuse("Object '" + defaultRuleResource + "' contains invalid data")
	}
	for _, name := range names {
		if slices.Contains(defaultRuleAttributes, name) {
			return refuse("Cannot update read-only attribute " + name)
		}
		return refuse("Unrecognized attribute(s) '" + name + "'")
	}
	return nil
}

func writeDefaultRuleNotFound(w http.ResponseWriter, id string) {
	writeError(w, http.StatusNotFound, "DefaultSecurityGroupRuleNotFound",
		fmt.Sprintf("Default Security Group rule %s does not exist", id))
}

func (h handler) showDefaultRule(w http.ResponseWriter, r *http.Request, _ string) {
	id := pathParam(r, "ruleID")
	template, err := h.service.GetDefaultSecurityGroupRule(id)
	if err != nil {
		writeDefaultRuleNotFound(w, id)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_default_security_group_rule", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		defaultRuleResource: selectFields(describeDefaultRule(template), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) deleteDefaultRule(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	id := pathParam(r, "ruleID")
	if _, err := h.service.GetDefaultSecurityGroupRule(id); err != nil {
		writeDefaultRuleNotFound(w, id)
		return
	}
	if !h.policyCaller(r).authorizeChange(w, "delete_default_security_group_rule",
		"get_default_security_group_rule", nil, policy.Target{}) {
		return
	}
	if err := h.service.DeleteDefaultSecurityGroupRule(id); err != nil {
		writeDefaultRuleNotFound(w, id)
		return
	}
	writeNoContent(w)
}

func (h handler) listDefaultRules(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The default security group rule list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "description", "remote_group_id", "remote_address_group_id",
		"direction", "protocol", "port_range_min", "port_range_max", "ethertype", "remote_ip_prefix",
		"used_in_default_sg", "used_in_non_default_sg", "revision_number") {
		return
	}
	options, ok := parseLegacyListOptions(w, query, "id", "remote_group_id", "remote_address_group_id",
		"direction", "protocol", "port_range_min", "port_range_max", "ethertype", "remote_ip_prefix")
	if !ok {
		return
	}
	filter := app.DefaultSecurityGroupRuleFilter{SecurityGroupRuleFilter: app.SecurityGroupRuleFilter{
		IDs: query["id"], Descriptions: query["description"], RemoteGroupIDs: query["remote_group_id"],
		RemoteAddressGroupIDs: query["remote_address_group_id"], Directions: query["direction"],
		Revisions: parseRevisionFilter(query),
	}}
	for _, target := range []struct {
		field   string
		convert func(string) (string, *neutronError)
		values  *[]string
	}{
		{"protocol", parseRuleProtocolFilter, &filter.Protocols},
		{"ethertype", parseRuleEtherTypeFilter, &filter.EtherTypes},
	} {
		for _, text := range query[target.field] {
			value, fault := target.convert(text)
			if fault != nil {
				writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
				return
			}
			*target.values = append(*target.values, value)
		}
	}
	for _, target := range []struct {
		field  string
		values *[]int
	}{{"port_range_min", &filter.PortRangeMinimums}, {"port_range_max", &filter.PortRangeMaximums}} {
		for _, text := range query[target.field] {
			port, fault := parseRulePort([]byte(fmt.Sprintf("%q", text)))
			if fault != nil {
				writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
				return
			}
			*target.values = append(*target.values, *port)
		}
	}
	for _, text := range query["remote_ip_prefix"] {
		prefix, err := parseRemoteIPFilter(text)
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidCIDR", fmt.Sprintf("Invalid CIDR %s given as IP prefix.", text))
			return
		}
		filter.RemoteIPPrefixes = append(filter.RemoteIPPrefixes, prefix)
	}
	for _, target := range []struct {
		field  string
		values *[]bool
	}{{"used_in_default_sg", &filter.UsedInDefault}, {"used_in_non_default_sg", &filter.UsedInNonDefault}} {
		if len(query[target.field]) == 0 {
			continue
		}
		states, err := parseNativeBooleanFilters(query[target.field])
		if err != nil {
			writeRequestError(w, err)
			return
		}
		*target.values = states
	}
	page := h.service.ListDefaultSecurityGroupRules(filter, options)
	response := map[string]any{}
	items := []any{}
	fields := requestedFields(query)
	var shown []string
	if h.policyCaller(r).allowed("get_default_security_group_rule", policy.Target{}) {
		for _, template := range page.Items {
			shown = append(shown, template.Rule.ID)
			items = append(items, selectFields(describeDefaultRule(template), fields))
		}
	}
	response[defaultRuleResource+"s"] = items
	if links := h.shownLinks(r, Path+"/default-security-group-rules", shown); len(links) > 0 {
		response[defaultRuleResource+"s_links"] = links
	}
	writeJSON(w, http.StatusOK, response)
}
