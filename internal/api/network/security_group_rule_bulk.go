package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func parseBulkSecurityGroupRules(data []byte) ([]createSecurityGroupRuleParams, bool, *neutronError) {
	envelope, err := readUniqueObject(data)
	if err != nil {
		return nil, false, nil
	}
	value, bulk := envelope["security_group_rules"]
	if !bulk {
		return nil, false, nil
	}
	invalid := &neutronError{Type: "HTTPBadRequest", Message: "Body contains invalid data"}
	if len(envelope) != 1 || !utf8.Valid(data) {
		return nil, true, invalid
	}
	var items []json.RawMessage
	if err := json.Unmarshal(value, &items); err != nil {
		var decoded any
		if json.Unmarshal(value, &decoded) == nil {
			empty := false
			switch v := decoded.(type) {
			case bool:
				empty = !v
			case float64:
				empty = v == 0
			case string:
				empty = v == ""
			case map[string]any:
				empty = len(v) == 0
			}
			if empty {
				return nil, true, &neutronError{Type: "HTTPBadRequest", Message: "Resources required"}
			}
		}
		return nil, true, invalid
	}
	if len(items) == 0 {
		return nil, true, &neutronError{Type: "HTTPBadRequest", Message: "Resources required"}
	}
	params := make([]createSecurityGroupRuleParams, len(items))
	for i, item := range items {
		fields, err := readUniqueObject(item)
		if err != nil {
			return nil, true, invalid
		}
		if _, wrapped := fields["security_group_rule"]; !wrapped {
			item, err = json.Marshal(map[string]json.RawMessage{"security_group_rule": item})
			if err != nil {
				return nil, true, invalid
			}
		}
		parsed, fault := parseCreateSecurityGroupRule(item)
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
