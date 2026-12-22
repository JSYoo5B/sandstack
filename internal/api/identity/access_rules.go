package identity

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var accessRuleMethods = []string{"DELETE", "GET", "HEAD", "PATCH", "POST", "PUT"}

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
	query := r.URL.Query()
	rules, err := h.service.ListAccessRules(token, pathParam(r, "userID"), appidentity.AccessRuleFilter{
		Service: query.Get("service"), Path: query.Get("path"), Method: query.Get("method"),
		Inexact: appidentity.InexactListFilters(query, "service", "path", "method"),
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_access_rules", "Unable to process the access rule.")
		return
	}
	bodies := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		bodies = append(bodies, h.accessRuleMember(r, rule))
	}
	writeJSON(w, r, http.StatusOK, struct {
		AccessRules []map[string]any `json:"access_rules"`
		Links       projectListLinks `json:"links"`
	}{AccessRules: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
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

func parseAccessRule(raw json.RawMessage) (domainidentity.AccessRule, bool) {
	var request accessRuleRequest
	if err := json.Unmarshal(raw, &request); err != nil || strings.TrimSpace(string(raw))[0] != '{' {
		return domainidentity.AccessRule{}, false
	}
	var rule domainidentity.AccessRule
	if request.ID != nil {
		if !validIDString(*request.ID) {
			return domainidentity.AccessRule{}, false
		}
		rule.ID = *request.ID
	}
	if request.Service != nil {
		if !validIDString(*request.Service) {
			return domainidentity.AccessRule{}, false
		}
		rule.Service = *request.Service
	}
	if request.Path != nil {
		if utf8.RuneCountInString(*request.Path) > 225 || !strings.HasPrefix(*request.Path, "/") {
			return domainidentity.AccessRule{}, false
		}
		rule.Path = *request.Path
	}
	if request.Method != nil {
		if !slices.Contains(accessRuleMethods, *request.Method) {
			return domainidentity.AccessRule{}, false
		}
		rule.Method = *request.Method
	}
	return rule, true
}

func validIDString(value string) bool {
	return len(value) >= 1 && len(value) <= 64 && roleIDPattern.MatchString(value)
}
