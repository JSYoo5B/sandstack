package compute

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const (
	securityGroupsRemovedMicroversion = 36
	maxSecurityGroupItems             = 1000
	securityGroupPolicyPrefix         = "os_compute_api:os-security-groups:"
	securityGroupIDFault              = "Security group id should be uuid"
)

var (
	securityGroupText = schema{typeRule("string"), maxLengthRule(255)}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/security_groups.py
	securityGroupSchema = schema{
		typeRule("object"),
		propertiesRule(property{"security_group", schema{
			typeRule("object"),
			propertiesRule(property{"name", securityGroupText}, property{"description", securityGroupText}),
			requiredRule("name", "description"),
		}}),
		requiredRule("security_group"),
	}
	securityGroupRuleSchema = schema{
		typeRule("object"),
		propertiesRule(property{"security_group_rule", schema{
			typeRule("object"),
			propertiesRule(
				property{"group_id", schema{typeRule("string", "null"), uuidFormatRule()}},
				property{"parent_group_id", schema{typeRule("string"), uuidFormatRule()}},
			),
			requiredRule("parent_group_id"),
		}}),
		requiredRule("security_group_rule"),
	}
)

type securityGroupHandler func(http.ResponseWriter, *http.Request, appcompute.SecurityGroupCaller)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/security_groups.py
func (h handler) registerSecurityGroupProxy(router chi.Router, prefix string) {
	groups := prefix + "/os-security-groups"
	router.Get(groups, h.withSecurityGroupCaller("get", h.listSecurityGroupProxy))
	router.Post(groups, h.withSecurityGroupBody("create", securityGroupSchema, h.createSecurityGroupProxy))
	router.Get(groups+"/{groupID}", h.withSecurityGroupCaller("show", h.showSecurityGroupProxy))
	router.Put(groups+"/{groupID}", h.withSecurityGroupBody("update", securityGroupSchema, h.updateSecurityGroupProxy))
	router.Delete(groups+"/{groupID}", h.withSecurityGroupCaller("delete", h.deleteSecurityGroupProxy))
	rules := prefix + "/os-security-group-rules"
	router.Post(rules, h.withSecurityGroupBody("rule:create", securityGroupRuleSchema, h.createSecurityGroupRuleProxy))
	router.Delete(rules+"/{ruleID}", h.withSecurityGroupCaller("rule:delete", h.deleteSecurityGroupRuleProxy))
}

func (h handler) securityGroupCaller(
	w http.ResponseWriter, scope requestScope, action string,
) (appcompute.SecurityGroupCaller, bool) {
	if scope.version.atLeast(securityGroupsRemovedMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
		return appcompute.SecurityGroupCaller{}, false
	}
	caller := appcompute.SecurityGroupCaller{ProjectID: scope.projectID, Admin: scope.admin}
	return caller, h.authorizeProject(w, scope, securityGroupPolicyPrefix+action)
}

func (h handler) withSecurityGroupCaller(action string, next securityGroupHandler) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if caller, ok := h.securityGroupCaller(w, scope, action); ok {
			next(w, r, caller)
		}
	})
}

func (h handler) withSecurityGroupBody(
	action string, rules schema,
	next func(http.ResponseWriter, *http.Request, appcompute.SecurityGroupCaller, pyValue),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		body, ok := readNovaBody(w, r, "security group")
		if !ok {
			return
		}
		if scope.version.atLeast(securityGroupsRemovedMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		if !validateNovaBody(w, body, rules) {
			return
		}
		if caller, ok := h.securityGroupCaller(w, scope, action); ok {
			next(w, r, caller, body)
		}
	})
}

func (h handler) listSecurityGroupProxy(
	w http.ResponseWriter, r *http.Request, caller appcompute.SecurityGroupCaller,
) {
	query := r.URL.Query()
	page := map[string]int{"offset": 0, "limit": 0}
	for name := range page {
		for _, text := range query[name] {
			if strings.Trim(text, "0123456789") != "" {
				writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input for query parameters "+name+
					". Value: "+text+". "+pythonRepr(text)+" does not match '^[0-9]*$'")
				return
			}
		}
		if values := query[name]; len(values) > 0 {
			number, err := strconv.Atoi(values[len(values)-1])
			if err != nil {
				writeFault(w, http.StatusBadRequest, "badRequest", name+" param must be an integer")
				return
			}
			page[name] = number
		}
	}
	limit := page["limit"]
	if limit == 0 || limit > maxSecurityGroupItems {
		limit = maxSecurityGroupItems
	}
	_, allProjects := query["all_tenants"]
	groups, err := h.servers.SecurityGroupPage(caller, allProjects, page["offset"], limit)
	if writeSecurityGroupError(w, err) {
		return
	}
	response := make([]serverSecurityGroupBody, len(groups))
	for i, group := range groups {
		response[i] = describeServerSecurityGroup(group)
	}
	writeJSON(w, http.StatusOK, map[string]any{"security_groups": response})
}

func (h handler) showSecurityGroupProxy(
	w http.ResponseWriter, r *http.Request, caller appcompute.SecurityGroupCaller,
) {
	groupID := pathParam(r, "groupID")
	if !isUUIDLike(groupID) {
		writeFault(w, http.StatusBadRequest, "badRequest", securityGroupIDFault)
		return
	}
	group, err := h.servers.SecurityGroup(caller, groupID)
	writeSecurityGroup(w, group, err)
}

func (h handler) createSecurityGroupProxy(
	w http.ResponseWriter, _ *http.Request, caller appcompute.SecurityGroupCaller, body pyValue,
) {
	fields, _ := body.field("security_group")
	name, _ := fields.field("name")
	description, _ := fields.field("description")
	group, err := h.servers.CreateSecurityGroup(caller, name.text, description.text)
	writeSecurityGroup(w, group, err)
}

func (h handler) updateSecurityGroupProxy(
	w http.ResponseWriter, r *http.Request, caller appcompute.SecurityGroupCaller, body pyValue,
) {
	groupID := pathParam(r, "groupID")
	if !isUUIDLike(groupID) {
		writeFault(w, http.StatusBadRequest, "badRequest", securityGroupIDFault)
		return
	}
	fields, _ := body.field("security_group")
	name, _ := fields.field("name")
	description, _ := fields.field("description")
	group, err := h.servers.UpdateSecurityGroup(caller, groupID, name.text, description.text)
	writeSecurityGroup(w, group, err)
}

func (h handler) deleteSecurityGroupProxy(
	w http.ResponseWriter, r *http.Request, caller appcompute.SecurityGroupCaller,
) {
	groupID := pathParam(r, "groupID")
	if !isUUIDLike(groupID) {
		writeFault(w, http.StatusBadRequest, "badRequest", securityGroupIDFault)
		return
	}
	if !writeSecurityGroupError(w, h.servers.DeleteSecurityGroup(caller, groupID)) {
		writeEmpty(w, http.StatusAccepted)
	}
}

func (h handler) createSecurityGroupRuleProxy(
	w http.ResponseWriter, _ *http.Request, caller appcompute.SecurityGroupCaller, body pyValue,
) {
	fields, _ := body.field("security_group_rule")
	parent, _ := fields.field("parent_group_id")
	request := appcompute.SecurityGroupRuleRequest{ParentGroupID: parent.text}
	if group, ok := fields.field("group_id"); ok && group.kind == pyString {
		request.GroupID = &group.text
	}
	request.Protocol = ruleText(fields, "ip_protocol")
	request.CIDR = ruleText(fields, "cidr")
	var fromOK, toOK bool
	request.FromPort, fromOK = rulePort(fields, "from_port")
	request.ToPort, toOK = rulePort(fields, "to_port")
	if !fromOK || !toOK {
		writeSecurityGroupUnexpected(w, "<class 'TypeError'>")
		return
	}
	rule, err := h.servers.CreateSecurityGroupRule(caller, request)
	if writeSecurityGroupError(w, err) {
		return
	}
	described := describeServerSecurityGroup(appcompute.ServerSecurityGroup{
		Rules: []appcompute.ServerSecurityGroupRule{rule},
	})
	writeJSON(w, http.StatusOK, map[string]any{"security_group_rule": described.Rules[0]})
}

func (h handler) deleteSecurityGroupRuleProxy(
	w http.ResponseWriter, r *http.Request, caller appcompute.SecurityGroupCaller,
) {
	ruleID := pathParam(r, "ruleID")
	if !isUUIDLike(ruleID) {
		writeFault(w, http.StatusBadRequest, "badRequest", securityGroupIDFault)
		return
	}
	if !writeSecurityGroupError(w, h.servers.DeleteSecurityGroupRule(caller, ruleID)) {
		writeEmpty(w, http.StatusAccepted)
	}
}

func ruleText(fields pyValue, name string) string {
	value, ok := fields.field(name)
	switch {
	case !ok || value.kind == pyNull:
		return ""
	case value.kind == pyString:
		return value.text
	default:
		return value.repr()
	}
}

func rulePort(fields pyValue, name string) (appcompute.SecurityGroupRulePort, bool) {
	value, ok := fields.field(name)
	if !ok || value.kind == pyNull {
		return appcompute.SecurityGroupRulePort{}, true
	}
	port := appcompute.SecurityGroupRulePort{Given: true}
	switch value.kind {
	case pyInt, pyFloat:
		port.Numeric, port.Value = true, int(value.number)
	case pyBool:
		port.Numeric = true
		if value.repr() == "True" {
			port.Value = 1
		}
	case pyString:
		number, err := strconv.Atoi(strings.TrimSpace(value.text))
		port.Numeric, port.Value = err == nil, number
	default:
		return port, false
	}
	return port, true
}

func writeSecurityGroup(w http.ResponseWriter, group appcompute.ServerSecurityGroup, err error) {
	if !writeSecurityGroupError(w, err) {
		writeJSON(w, http.StatusOK, map[string]any{"security_group": describeServerSecurityGroup(group)})
	}
}

func writeSecurityGroupUnexpected(w http.ResponseWriter, class string) {
	writeFault(w, http.StatusInternalServerError, "computeFault", "Unexpected API Error. Please report this at "+
		"http://bugs.launchpad.net/nova/ and attach the Nova API log if possible.\n"+class)
}

func writeSecurityGroupError(w http.ResponseWriter, err error) bool {
	var groupErr *appcompute.SecurityGroupError
	switch {
	case err == nil:
		return false
	case !errors.As(err, &groupErr):
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to use the security group.")
	case errors.Is(err, appcompute.ErrSecurityGroupNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", groupErr.Message)
	case errors.Is(err, appcompute.ErrSecurityGroupLimit):
		writeFault(w, http.StatusForbidden, "forbidden", groupErr.Message)
	case errors.Is(err, appcompute.ErrSecurityGroupUnexpected):
		writeSecurityGroupUnexpected(w, groupErr.Message)
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", groupErr.Message)
	}
	return true
}
