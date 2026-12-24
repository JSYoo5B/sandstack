package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func registerAccessRules(router chi.Router, h handler) {
	rulesPath := identityPath + "/users/{userID}/access_rules"
	getAndHead(router, rulesPath, h.listAccessRules)
	getAndHead(router, rulesPath+"/{accessRuleID}", h.getAccessRule)
	router.Delete(rulesPath+"/{accessRuleID}", h.deleteAccessRule)
}

func (h handler) listAccessRules(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	rules, page, err := h.service.ListAccessRulesPage(token, pathParam(r, "userID"), appidentity.AccessRuleFilter{
		Service: query.Get("service"), Path: query.Get("path"), Method: query.Get("method"),
		Limit:   query.Get("limit"),
		Inexact: appidentity.InexactListFilters(query, "service", "path", "method"),
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_access_rules", "Unable to process the access rule.")
		return
	}
	bodies := make([]map[string]any, 0, len(rules))
	lastID := ""
	for _, rule := range rules {
		bodies = append(bodies, h.accessRuleMember(r, rule))
		lastID = rule.ID
	}
	writeJSON(w, r, http.StatusOK, struct {
		AccessRules []map[string]any `json:"access_rules"`
		Links       projectListLinks `json:"links"`
		Truncated   bool             `json:"truncated,omitempty"`
	}{
		AccessRules: bodies, Links: h.limitCollectionLinks(r, page.Truncated, lastID, page.Limit),
		Truncated: page.Truncated,
	})
}

func (h handler) getAccessRule(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	rule, err := h.service.GetAccessRule(token, pathParam(r, "userID"), pathParam(r, "accessRuleID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_access_rule", "Unable to process the access rule.")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"access_rule": h.accessRuleMember(r, rule)})
}

func (h handler) deleteAccessRule(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	err := h.service.DeleteAccessRule(token, pathParam(r, "userID"), pathParam(r, "accessRuleID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:delete_access_rule", "Unable to process the access rule.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) accessRuleMember(r *http.Request, rule domainidentity.AccessRule) map[string]any {
	body := accessRuleBodies([]domainidentity.AccessRule{rule})[0]
	return map[string]any{
		"id":      body.ID,
		"service": body.Service,
		"path":    body.Path,
		"method":  body.Method,
		"links":   projectLinks{Self: h.endpointURL(r, identityPath+"/access_rules/"+rule.ID)},
	}
}

func accessRuleBodies(rules []domainidentity.AccessRule) []accessRuleBody {
	bodies := make([]accessRuleBody, 0, len(rules))
	for _, rule := range rules {
		bodies = append(bodies, accessRuleBody{
			ID: rule.ID, Service: stringOrNull(rule.Service), Path: stringOrNull(rule.Path), Method: stringOrNull(rule.Method),
		})
	}
	return bodies
}

func stringOrNull(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
