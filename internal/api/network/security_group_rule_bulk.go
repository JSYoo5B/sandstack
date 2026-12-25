package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var errForeignRuleOwner = &neutronError{}

func parseBulkSecurityGroupRules(
	data []byte, rejectOwner func(body []byte) bool,
) ([]createSecurityGroupRuleParams, bool, *neutronError) {
	bodies, bulk, fault := splitBulkCreate(data, "security_group_rules", "security_group_rule")
	if !bulk || fault != nil {
		return nil, bulk, fault
	}
	params := make([]createSecurityGroupRuleParams, len(bodies))
	for i, body := range bodies {
		if rejectOwner(body) {
			return nil, true, errForeignRuleOwner
		}
		parsed, fault := parseCreateSecurityGroupRule(body)
		if fault != nil {
			return nil, true, fault
		}
		params[i] = parsed
	}
	return params, true, nil
}

func (h handler) createSecurityGroupRules(
	w http.ResponseWriter, r *http.Request, projectID string, params []createSecurityGroupRuleParams,
) {
	caller := h.policyCaller(r)
	owners := make([]string, len(params))
	for i, item := range params {
		owner, fault := caller.resourceOwner(projectID, item.requestOwnership)
		if fault != nil {
			writeResourceRequestError(w, fault)
			return
		}
		owners[i] = owner
	}
	groupID := params[0].groupID
	actingProjects := make([]string, len(params))
	for i, item := range params {
		acting, ok := h.authorizeSecurityGroupRuleCreate(w, r, owners[i], item.groupID)
		if !ok {
			return
		}
		actingProjects[i] = acting
	}
	for i, item := range params {
		if item.groupID != groupID {
			writeError(w, http.StatusBadRequest, "SecurityGroupNotSingleGroupRules",
				"Only allowed to update rules for one security profile at a time")
			return
		}
		if owners[i] != owners[0] {
			writeError(w, http.StatusBadRequest, "SecurityGroupRulesNotSingleProject",
				"Multiple project_ids in bulk security group rule create not allowed")
			return
		}
	}
	projectID = actingProjects[0]
	rules := make([]domain.SecurityGroupRule, len(params))
	for i, item := range params {
		if fault := item.check(); fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		rules[i] = item.rule
		rules[i].ProjectID = owners[0]
	}
	details, err := h.service.CreateSecurityGroupRulesAs(h.policyCaller(r).appCaller(), projectID, groupID, rules)
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	var existing *app.SecurityGroupRuleExistsError
	var missing *app.SecurityGroupNotFoundError
	var addresses *app.AddressGroupLookupError
	switch {
	case errors.As(err, &addresses):
		writeAddressGroupError(w, addresses.ID, err)
	case errors.Is(err, app.ErrSecurityGroupRuleForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "rule:create_security_group_rule is disallowed by policy")
	case errors.Is(err, app.ErrSecurityGroupNotFound):
		if errors.As(err, &missing) {
			groupID = missing.ID
		}
		writeError(w, http.StatusNotFound, "SecurityGroupNotFound",
			fmt.Sprintf("Security group %s does not exist", groupID))
	case errors.Is(err, app.ErrDuplicateSecurityGroupRuleInPost):
		writeError(w, http.StatusConflict, "DuplicateSecurityGroupRuleInPost", "Duplicate Security Group Rule in POST.")
	case errors.As(err, &existing):
		writeError(w, http.StatusConflict, "SecurityGroupRuleExists",
			fmt.Sprintf("Security group rule already exists. Rule id is %s.", existing.RuleID))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to create the security group rules.")
	default:
		items := make([]securityGroupRuleBody, len(details))
		for i, detail := range details {
			items[i] = describeStandaloneSecurityGroupRule(detail)
		}
		writeJSON(w, http.StatusCreated, struct {
			Rules []securityGroupRuleBody `json:"security_group_rules"`
		}{Rules: items})
	}
}
