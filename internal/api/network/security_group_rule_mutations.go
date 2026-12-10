package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func (h handler) createSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "security group rule")
	if !ok {
		return
	}
	if params, bulk, fault := parseBulkSecurityGroupRules(data); bulk {
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		h.createSecurityGroupRules(w, projectID, params)
		return
	}
	params, fault := parseCreateSecurityGroupRule(data)
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	if !params.matches(projectID) {
		writeError(w, http.StatusBadRequest, "BadRequest", "Security group rule ownership must match the authenticated project.")
		return
	}
	detail, err := h.service.CreateSecurityGroupRule(projectID, params.groupID, params.rule)
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	var existing *app.SecurityGroupRuleExistsError
	switch {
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
		writeJSON(w, http.StatusCreated, securityGroupRuleResponse{Rule: describeStandaloneSecurityGroupRule(detail)})
	}
}

func (h handler) deleteSecurityGroupRule(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	err := h.service.DeleteSecurityGroupRule(projectID, pathParam(r, "ruleID"))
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
