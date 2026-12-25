package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (h handler) createSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "security group rule")
	if !ok {
		return
	}
	rejectOwner := func(body []byte) bool {
		return h.policyCaller(r).rejectForeignProject(w, body, "security_group_rule", projectID)
	}
	if params, bulk, fault := parseBulkSecurityGroupRules(data, rejectOwner); bulk {
		if fault == errForeignRuleOwner {
			return
		}
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		h.createSecurityGroupRules(w, r, projectID, params)
		return
	}
	if rejectOwner(data) {
		return
	}
	params, fault := parseCreateSecurityGroupRule(data)
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	projectID, ownership := h.policyCaller(r).resourceOwner(projectID, params.requestOwnership)
	if ownership != nil {
		writeResourceRequestError(w, ownership)
		return
	}
	ruleProject := projectID
	projectID, ok = h.authorizeSecurityGroupRuleCreate(w, r, projectID, params.groupID)
	if !ok {
		return
	}
	if fault := params.check(); fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	params.rule.ProjectID = ruleProject
	details, err := h.service.CreateSecurityGroupRulesAs(h.policyCaller(r).appCaller(), projectID, params.groupID,
		[]domain.SecurityGroupRule{params.rule})
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	var existing *app.SecurityGroupRuleExistsError
	var addresses *app.AddressGroupLookupError
	var missing *app.SecurityGroupNotFoundError
	switch {
	case errors.As(err, &addresses):
		writeAddressGroupError(w, addresses.ID, err)
	case errors.As(err, &missing):
		writeSecurityGroupNotFound(w, missing.ID)
	case errors.Is(err, app.ErrSecurityGroupNotFound):
		writeSecurityGroupNotFound(w, params.groupID)
	case errors.Is(err, app.ErrSecurityGroupRuleForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "rule:create_security_group_rule is disallowed by policy")
	case errors.As(err, &existing):
		writeError(w, http.StatusConflict, "SecurityGroupRuleExists",
			fmt.Sprintf("Security group rule already exists. Rule id is %s.", existing.RuleID))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to create the security group rule.")
	default:
		writeJSON(w, http.StatusCreated, securityGroupRuleResponse{Rule: describeStandaloneSecurityGroupRule(details[0])})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L633-L693
func (h handler) updateSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "security group rule")
	if !ok {
		return
	}
	if fault := checkSecurityGroupRuleUpdate(data); fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	ruleID := pathParam(r, "ruleID")
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupRuleTarget(ruleID)
	_, err := h.service.GetSecurityGroupRule(caller.acting(projectID, target, found), ruleID)
	switch {
	case errors.Is(err, app.ErrSecurityGroupRuleForbidden):
		writeResourceNotFound(w)
	case err != nil:
		writeSecurityGroupRuleNotFound(w, ruleID)
	case !caller.authorizeChange(w, "update_security_group_rule", "get_security_group_rule", nil, target):
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}

func (h handler) deleteSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	ruleID := pathParam(r, "ruleID")
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupRuleTarget(ruleID)
	projectID = caller.acting(projectID, target, found)
	if _, err := h.service.GetSecurityGroupRule(projectID, ruleID); err == nil &&
		!caller.authorizeChange(w, "delete_security_group_rule", "get_security_group_rule", nil, target) {
		return
	}
	err := h.service.DeleteSecurityGroupRule(projectID, ruleID, ifMatch)
	switch {
	case errors.Is(err, app.ErrSecurityGroupRuleForbidden):
		writeError(w, http.StatusNotFound, "HTTPNotFound", "The resource could not be found.")
	case errors.Is(err, app.ErrSecurityGroupRuleNotFound):
		writeSecurityGroupRuleNotFound(w, pathParam(r, "ruleID"))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to delete the security group rule.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h handler) authorizeSecurityGroupRuleCreate(
	w http.ResponseWriter, r *http.Request, projectID, groupID string,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupParentTarget(projectID, groupID)
	if !found {
		// The owner check loads the parent group for a member, so a missing
		// group is reported before the plugin checks the rule.
		if app.IsAdmin(caller.credentials) {
			return projectID, true
		}
		owned := policy.Target{"project_id": projectID, "tenant_id": projectID, "security_group:project_id": projectID}
		if caller.authorizeCreate(w, "create_security_group_rule", nil, owned) {
			writeSecurityGroupNotFound(w, groupID)
		}
		return "", false
	}
	if caller.global {
		projectID = target["security_group:project_id"].(string)
		target = withTarget(target, policy.Target{"project_id": projectID, "tenant_id": projectID})
	}
	if !caller.authorizeCreate(w, "create_security_group_rule", nil, target) {
		return "", false
	}
	return projectID, true
}
