package network

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

func (h handler) registerQoSRuleAlias(router chi.Router, kind qosRuleKind) {
	path := Path + "/qos/alias-" + strings.ReplaceAll(kind.collection(), "_", "-") + "/{ruleID}"
	router.Get(path, h.withProject(h.showQoSRuleAlias(kind)))
	router.Put(path, h.withProject(h.updateQoSRuleAlias(kind)))
	router.Delete(path, h.withProject(h.deleteQoSRuleAlias(kind)))
}

// An alias route names no parent policy, so the parent owner check of its
// policies fails for every caller who is not an administrator.
func (h handler) qosRuleAliasTarget(
	w http.ResponseWriter, r *http.Request, projectID string, kind qosRuleKind,
) (string, string, string, bool) {
	ruleID := pathParam(r, "ruleID")
	policyID, found := h.service.QoSRulePolicyID(kind.name, ruleID)
	if !found {
		writeQoSError(w, "", ruleID, app.ErrQoSRuleNotFound)
		return "", "", "", false
	}
	caller := h.policyCaller(r)
	parent, _, exists := h.qosRuleTarget(policyID)
	acting := caller.acting(projectID, parent, exists)
	if _, err := h.service.GetQoSRule(acting, policyID, kind.name, ruleID); err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return "", "", "", false
	}
	if !caller.unscoped && !caller.admin() {
		writeError(w, http.StatusInternalServerError, "PolicyCheckError",
			"Failed to check policy project_id:%(ext_parent:project_id)s because Unable to verify "+
				"match:%(ext_parent:project_id)s as the parent resource: ext_parent was not found.")
		return "", "", "", false
	}
	return acting, policyID, ruleID, true
}

func (h handler) showQoSRuleAlias(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		acting, policyID, ruleID, ok := h.qosRuleAliasTarget(w, r, projectID, kind)
		if !ok {
			return
		}
		rule, err := h.service.GetQoSRule(acting, policyID, kind.name, ruleID)
		if err != nil {
			writeQoSError(w, policyID, ruleID, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"alias_" + kind.member(): selectFields(describeQoSRule(rule), requestedFields(webob.Query(r.URL.RawQuery))),
		})
	}
}

func (h handler) updateQoSRuleAlias(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "QoS rule")
		if !ok {
			return
		}
		alias := kind
		alias.name = "alias_" + kind.name
		changes, requestErr := parseQoSRule(data, alias, false)
		if requestErr != nil {
			writeResourceRequestError(w, requestErr)
			return
		}
		acting, policyID, ruleID, ok := h.qosRuleAliasTarget(w, r, projectID, kind)
		if !ok {
			return
		}
		w, ifMatch, ok := refuseRevisionMatch(w, r, kind.name+"_rules")
		if !ok {
			return
		}
		rule, err := h.service.UpdateQoSRule(acting, policyID, kind.name, ruleID, changes, ifMatch)
		if err != nil {
			writeQoSError(w, policyID, ruleID, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"alias_" + kind.member(): describeQoSRule(rule)})
	}
}

func (h handler) deleteQoSRuleAlias(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !requireEmptyDeleteBody(w, r) {
			return
		}
		acting, policyID, ruleID, ok := h.qosRuleAliasTarget(w, r, projectID, kind)
		if !ok {
			return
		}
		w, ifMatch, ok := refuseRevisionMatch(w, r, kind.name+"_rules")
		if !ok {
			return
		}
		if err := h.service.DeleteQoSRule(acting, policyID, kind.name, ruleID, ifMatch); err != nil {
			writeQoSError(w, policyID, ruleID, err)
			return
		}
		writeNoContent(w)
	}
}
