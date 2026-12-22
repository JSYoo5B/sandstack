package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func parseBulkSecurityGroupRules(data []byte) ([]createSecurityGroupRuleParams, bool, *neutronError) {
	bodies, bulk, fault := splitBulkCreate(data, "security_group_rules", "security_group_rule")
	if !bulk || fault != nil {
		return nil, bulk, fault
	}
	params := make([]createSecurityGroupRuleParams, len(bodies))
	for i, body := range bodies {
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
	for _, item := range params {
		if !item.matches(projectID) {
			writeError(w, http.StatusBadRequest, "HTTPBadRequest",
				"Specifying 'project_id' other than the authenticated project in request is not allowed for the current user.")
			return
		}
	}
	groupID := params[0].groupID
	rules := make([]domain.SecurityGroupRule, len(params))
	for i, item := range params {
		if item.groupID != groupID {
			writeError(w, http.StatusBadRequest, "SecurityGroupNotSingleGroupRules",
				"Only allowed to update rules for one security profile at a time")
			return
		}
		rules[i] = item.rule
	}
	projectID, ok := h.authorizeSecurityGroupRuleCreate(w, r, projectID, groupID, len(rules))
	if !ok {
		return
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
