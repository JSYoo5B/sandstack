package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	qosPolicyIDField       = "qos_policy_id"
	qosPoliciesPath        = Path + "/qos/policies"
	qosBandwidthLimitType  = "bandwidth_limit"
	qosRuleDirectionEgress = "egress"
)

var qosPolicyFields = []string{
	"id", "name", "description", "shared", "project_id", "tenant_id", "rules", "tags",
	"created_at", "updated_at", "revision_number",
}

var qosBandwidthLimitRuleFields = []string{"id", "max_kbps", "max_burst_kbps"}

type qosPolicyRuleBody struct {
	ID           string `json:"id"`
	PolicyID     string `json:"qos_policy_id"`
	MaxKBps      int    `json:"max_kbps"`
	MaxBurstKBps int    `json:"max_burst_kbps"`
	Direction    string `json:"direction"`
	Type         string `json:"type"`
}

type qosPolicyBody struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Shared      bool                `json:"shared"`
	ProjectID   string              `json:"project_id"`
	TenantID    string              `json:"tenant_id"`
	Rules       []qosPolicyRuleBody `json:"rules"`
	Tags        []string            `json:"tags"`
	standardAttributesBody
}

type qosPolicyResponse struct {
	Policy qosPolicyBody `json:"policy"`
}

type qosBandwidthLimitRuleBody struct {
	ID           string `json:"id"`
	MaxKBps      int    `json:"max_kbps"`
	MaxBurstKBps int    `json:"max_burst_kbps"`
}

type qosBandwidthLimitRuleResponse struct {
	Rule qosBandwidthLimitRuleBody `json:"bandwidth_limit_rule"`
}

// parseQoSPolicyID returns nil for an absent attribute and an empty ID for null.
func parseQoSPolicyID(fields map[string]json.RawMessage) (*string, error) {
	var id *string
	if err := (resourceAttributes{fields: fields}).uuidOrNone(qosPolicyIDField, &id); err != nil {
		return nil, err
	}
	return id, nil
}

func (c policyCaller) qosAttachment(projectID string, id *string) *app.QoSAttachment {
	if id == nil {
		return nil
	}
	return &app.QoSAttachment{PolicyID: *id, ProjectID: projectID, AllProjects: c.global || c.unscoped}
}

func writeQoSAttachmentError(w http.ResponseWriter, err error) bool {
	var attachment *app.QoSAttachmentError
	if !errors.As(err, &attachment) {
		return false
	}
	if attachment.Removal {
		writeError(w, http.StatusForbidden, "PolicyRemoveAuthorizationError", fmt.Sprintf(
			"Failed to remove provided policy %s because you are not authorized.", attachment.PolicyID))
		return true
	}
	writeQoSError(w, attachment.PolicyID, "", app.ErrQoSPolicyNotFound)
	return true
}

func describeQoSPolicy(item domain.QoSPolicy) qosPolicyBody {
	rules := []qosPolicyRuleBody{}
	for _, rule := range item.Rules {
		rules = append(rules, qosPolicyRuleBody{
			ID: rule.ID, PolicyID: item.ID, MaxKBps: rule.MaxKBps, MaxBurstKBps: rule.MaxBurstKBps,
			Direction: qosRuleDirectionEgress, Type: qosBandwidthLimitType,
		})
	}
	return qosPolicyBody{
		ID: item.ID, Name: item.Name, Description: item.Description, Shared: item.Shared,
		ProjectID: item.ProjectID, TenantID: item.ProjectID, Rules: rules, Tags: []string{},
		standardAttributesBody: describeStandardAttributes(item.StandardAttributes),
	}
}

func describeQoSBandwidthLimitRule(rule domain.QoSBandwidthLimitRule) qosBandwidthLimitRuleBody {
	return qosBandwidthLimitRuleBody{ID: rule.ID, MaxKBps: rule.MaxKBps, MaxBurstKBps: rule.MaxBurstKBps}
}

func (h handler) registerQoS(router chi.Router) {
	router.Get(Path+"/qos/rule-types", h.withProject(h.listQoSRuleTypes))
	router.Get(qosPoliciesPath, h.withProject(h.listQoSPolicies))
	router.Post(qosPoliciesPath, h.withProject(h.createQoSPolicy))
	router.Get(qosPoliciesPath+"/{policyID}", h.withProject(withFieldsQuery(h.showQoSPolicy)))
	router.Put(qosPoliciesPath+"/{policyID}", h.withProject(h.updateQoSPolicy))
	router.Delete(qosPoliciesPath+"/{policyID}", h.withProject(h.deleteQoSPolicy))
	rules := qosPoliciesPath + "/{policyID}/bandwidth_limit_rules"
	router.Get(rules, h.withProject(h.listQoSBandwidthLimitRules))
	router.Post(rules, h.withProject(h.createQoSBandwidthLimitRule))
	router.Get(rules+"/{ruleID}", h.withProject(withFieldsQuery(h.showQoSBandwidthLimitRule)))
	router.Put(rules+"/{ruleID}", h.withProject(h.updateQoSBandwidthLimitRule))
	router.Delete(rules+"/{ruleID}", h.withProject(h.deleteQoSBandwidthLimitRule))
}

func (a resourceAttributes) qosDescription(target *string) *resourceRequestError {
	description, err := parseDescription(a.fields["description"])
	var invalid descriptionError
	if errors.As(err, &invalid) {
		return invalidAttribute("description", invalid.reason)
	}
	if description != nil {
		*target = *description
	}
	return nil
}

func parseCreateQoSPolicy(data []byte) (app.QoSPolicyCreate, requestOwnership, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "policy", qosPolicyFields)
	if err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	ownership, err := attributes.ownership()
	if err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	for _, field := range []string{"id", "rules", "tags", "created_at", "updated_at", "revision_number"} {
		if attributes.has(field) {
			return app.QoSPolicyCreate{}, requestOwnership{},
				badResourceRequest("Attribute '%s' not allowed in POST", field)
		}
	}
	var request app.QoSPolicyCreate
	if err := attributes.string("name", &request.Name, false, maxResourceNameLength); err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	var shared *bool
	if err := attributes.boolean("shared", &shared); err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	request.Shared = shared != nil && *shared
	if err := attributes.qosDescription(&request.Description); err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	return request, ownership, nil
}

func parseUpdateQoSPolicy(data []byte) (app.QoSPolicyUpdate, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "policy", qosPolicyFields)
	if err != nil {
		return app.QoSPolicyUpdate{}, err
	}
	if err := attributes.rejectReadOnly(
		"id", "tenant_id", "rules", "project_id", "tags", "created_at", "updated_at", "revision_number",
	); err != nil {
		return app.QoSPolicyUpdate{}, err
	}
	var changes app.QoSPolicyUpdate
	if attributes.has("name") {
		changes.Name = new(string)
		if err := attributes.string("name", changes.Name, false, maxResourceNameLength); err != nil {
			return app.QoSPolicyUpdate{}, err
		}
	}
	if err := attributes.boolean("shared", &changes.Shared); err != nil {
		return app.QoSPolicyUpdate{}, err
	}
	if attributes.has("description") {
		changes.Description = new(string)
		if err := attributes.qosDescription(changes.Description); err != nil {
			return app.QoSPolicyUpdate{}, err
		}
	}
	return changes, nil
}

func (a resourceAttributes) qosRate(field string, target **int) *resourceRequestError {
	if err := a.integer(field, target, false); err != nil || *target == nil {
		return err
	}
	switch value := **target; {
	case value < 0:
		return invalidAttribute(field, fmt.Sprintf("'%d' is too small - must be at least '0'", value))
	case value > math.MaxInt32:
		return invalidAttribute(field,
			fmt.Sprintf("'%d' is too large - must be no larger than '%d'", value, math.MaxInt32))
	}
	return nil
}

func parseQoSBandwidthLimitRule(data []byte, create bool) (app.QoSBandwidthLimitRuleUpdate, *resourceRequestError) {
	var rule app.QoSBandwidthLimitRuleUpdate
	attributes, err := readResourceAttributes(data, "bandwidth_limit_rule", qosBandwidthLimitRuleFields)
	if err != nil {
		return rule, err
	}
	if create {
		if attributes.has("id") {
			return rule, badResourceRequest("Attribute 'id' not allowed in POST")
		}
		if err := attributes.require("max_kbps"); err != nil {
			return rule, err
		}
	} else if err := attributes.rejectReadOnly("id"); err != nil {
		return rule, err
	}
	if err := attributes.qosRate("max_kbps", &rule.MaxKBps); err != nil {
		return rule, err
	}
	if err := attributes.qosRate("max_burst_kbps", &rule.MaxBurstKBps); err != nil {
		return rule, err
	}
	return rule, nil
}

func (h handler) createQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "QoS policy")
	if !ok {
		return
	}
	if rejectUnsupportedBulk(w, data, "policies", "policy") {
		return
	}
	request, ownership, requestErr := parseCreateQoSPolicy(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	caller := h.policyCaller(r)
	owner, requestErr := caller.resourceOwner(projectID, ownership)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	target := policy.Target{"project_id": owner, "tenant_id": owner, "shared": request.Shared}
	if !caller.authorizeCreate(w, "create_policy", nil, target) {
		return
	}
	item, err := h.service.CreateQoSPolicy(owner, request)
	if err != nil {
		writeQoSError(w, "", "", err)
		return
	}
	writeJSON(w, http.StatusCreated, qosPolicyResponse{Policy: describeQoSPolicy(item)})
}

func (h handler) showQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	target, found := h.service.QoSPolicyTarget(policyID)
	item, err := h.service.GetQoSPolicy(caller.acting(projectID, target, found), policyID)
	if err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	if !caller.authorizeShow(w, "get_policy", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Policy any `json:"policy"`
	}{Policy: selectFields(describeQoSPolicy(item), requestedFields(r.URL.Query()))})
}

func (h handler) authorizeQoSPolicyChange(
	w http.ResponseWriter, r *http.Request, projectID, policyID, action string,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.QoSPolicyTarget(policyID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetQoSPolicy(acting, policyID); err != nil {
		writeQoSError(w, policyID, "", err)
		return "", false
	}
	return acting, caller.authorizeChange(w, action, "get_policy", nil, target)
}

func (h handler) updateQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "QoS policy")
	if !ok {
		return
	}
	changes, requestErr := parseUpdateQoSPolicy(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	policyID := pathParam(r, "policyID")
	acting, ok := h.authorizeQoSPolicyChange(w, r, projectID, policyID, "update_policy")
	if !ok {
		return
	}
	item, err := h.service.UpdateQoSPolicy(acting, policyID, changes)
	if err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	writeJSON(w, http.StatusOK, qosPolicyResponse{Policy: describeQoSPolicy(item)})
}

func (h handler) deleteQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	policyID := pathParam(r, "policyID")
	acting, ok := h.authorizeQoSPolicyChange(w, r, projectID, policyID, "delete_policy")
	if !ok {
		return
	}
	if err := h.service.DeleteQoSPolicy(acting, policyID); err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	writeNoContent(w)
}

// qosRuleTarget carries the owner of the parent policy, which the rule
// policies check instead of an owner of the rule.
func (h handler) qosRuleTarget(policyID string) (policy.Target, policy.Target, bool) {
	parent, found := h.service.QoSPolicyTarget(policyID)
	owner := app.TargetOwner(parent)
	return parent, policy.Target{"ext_parent_policy_id": policyID, "ext_parent:project_id": owner}, found
}

func (h handler) createQoSBandwidthLimitRule(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "QoS rule")
	if !ok {
		return
	}
	request, requestErr := parseQoSBandwidthLimitRule(data, true)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	parent, target, found := h.qosRuleTarget(policyID)
	if !found {
		writeQoSError(w, policyID, "", app.ErrQoSPolicyNotFound)
		return
	}
	if !caller.authorizeCreate(w, "create_policy_bandwidth_limit_rule", nil, target) {
		return
	}
	rule := domain.QoSBandwidthLimitRule{MaxKBps: *request.MaxKBps}
	if request.MaxBurstKBps != nil {
		rule.MaxBurstKBps = *request.MaxBurstKBps
	}
	rule, err := h.service.CreateQoSBandwidthLimitRule(caller.acting(projectID, parent, found), policyID, rule)
	if err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	writeJSON(w, http.StatusCreated, qosBandwidthLimitRuleResponse{Rule: describeQoSBandwidthLimitRule(rule)})
}

func (h handler) showQoSBandwidthLimitRule(w http.ResponseWriter, r *http.Request, projectID string) {
	policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
	caller := h.policyCaller(r)
	parent, target, found := h.qosRuleTarget(policyID)
	rule, err := h.service.GetQoSBandwidthLimitRule(caller.acting(projectID, parent, found), policyID, ruleID)
	if err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return
	}
	if !caller.authorizeShow(w, "get_policy_bandwidth_limit_rule", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Rule any `json:"bandwidth_limit_rule"`
	}{Rule: selectFields(describeQoSBandwidthLimitRule(rule), requestedFields(r.URL.Query()))})
}

func (h handler) authorizeQoSRuleChange(
	w http.ResponseWriter, r *http.Request, projectID, policyID, ruleID, action string,
) (string, bool) {
	caller := h.policyCaller(r)
	parent, target, found := h.qosRuleTarget(policyID)
	acting := caller.acting(projectID, parent, found)
	if _, err := h.service.GetQoSBandwidthLimitRule(acting, policyID, ruleID); err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return "", false
	}
	return acting, caller.authorizeChange(w, action, "get_policy_bandwidth_limit_rule", nil, target)
}

func (h handler) updateQoSBandwidthLimitRule(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "QoS rule")
	if !ok {
		return
	}
	changes, requestErr := parseQoSBandwidthLimitRule(data, false)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
	acting, ok := h.authorizeQoSRuleChange(
		w, r, projectID, policyID, ruleID, "update_policy_bandwidth_limit_rule")
	if !ok {
		return
	}
	rule, err := h.service.UpdateQoSBandwidthLimitRule(acting, policyID, ruleID, changes)
	if err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return
	}
	writeJSON(w, http.StatusOK, qosBandwidthLimitRuleResponse{Rule: describeQoSBandwidthLimitRule(rule)})
}

func (h handler) deleteQoSBandwidthLimitRule(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
	acting, ok := h.authorizeQoSRuleChange(
		w, r, projectID, policyID, ruleID, "delete_policy_bandwidth_limit_rule")
	if !ok {
		return
	}
	if err := h.service.DeleteQoSBandwidthLimitRule(acting, policyID, ruleID); err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return
	}
	writeNoContent(w)
}

func parseQoSListQuery(w http.ResponseWriter, r *http.Request, known ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The QoS list query is malformed.")
		return nil, false
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, known...) {
		return nil, false
	}
	return query, true
}

func (h handler) listQoSPolicies(w http.ResponseWriter, r *http.Request, projectID string) {
	query, ok := parseQoSListQuery(w, r, "id", "name", "description", "shared", "project_id", "tenant_id")
	if !ok {
		return
	}
	filter := app.QoSPolicyListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"],
	}
	if values := query["shared"]; len(values) > 0 {
		states, err := parseNativeBooleanFilters(values)
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			return
		}
		filter.Shared = states
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, qosPolicySortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page := h.service.ListQoSPoliciesPage(projectID, filter, options)
	response := struct {
		Policies []any      `json:"policies"`
		Links    []pageLink `json:"policies_links,omitempty"`
	}{Policies: []any{}, Links: h.pageLinks(r, qosPoliciesPath, page.PageLinks)}
	for _, item := range page.Items {
		target, _ := h.service.QoSPolicyTarget(item.ID)
		if caller.allowed("get_policy", target) {
			response.Policies = append(response.Policies, selectFields(describeQoSPolicy(item), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) listQoSBandwidthLimitRules(w http.ResponseWriter, r *http.Request, projectID string) {
	query, ok := parseQoSListQuery(w, r, qosBandwidthLimitRuleFields...)
	if !ok {
		return
	}
	filter := app.QoSBandwidthLimitRuleListFilter{IDs: query["id"]}
	for field, target := range map[string]*[]int{
		"max_kbps": &filter.MaxKBps, "max_burst_kbps": &filter.MaxBursts,
	} {
		for _, value := range query[field] {
			encoded, _ := json.Marshal(value)
			number, valid := pythonInteger(encoded)
			if !valid {
				writeError(w, http.StatusBadRequest, "InvalidInput",
					fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", value))
				return
			}
			*target = append(*target, number)
		}
	}
	// A policy holds at most one rule, so a valid order never changes the list.
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, qosRuleSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	parent, target, found := h.qosRuleTarget(policyID)
	page, err := h.service.ListQoSBandwidthLimitRulesPage(
		caller.acting(projectID, parent, found), policyID, filter, options)
	if err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	response := struct {
		Rules []any      `json:"bandwidth_limit_rules"`
		Links []pageLink `json:"bandwidth_limit_rules_links,omitempty"`
	}{Rules: []any{}, Links: h.pageLinks(r, qosPoliciesPath+"/"+policyID+"/bandwidth_limit_rules", page.PageLinks)}
	fields := requestedFields(query)
	if caller.allowed("get_policy_bandwidth_limit_rule", target) {
		for _, rule := range page.Items {
			response.Rules = append(response.Rules, selectFields(describeQoSBandwidthLimitRule(rule), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) listQoSRuleTypes(w http.ResponseWriter, r *http.Request, _ string) {
	query, ok := parseQoSListQuery(w, r, "type")
	if !ok {
		return
	}
	response := struct {
		RuleTypes []any `json:"rule_types"`
	}{RuleTypes: []any{}}
	wanted := query["type"]
	if h.policyCaller(r).allowed("get_rule_type", policy.Target{}) &&
		(len(wanted) == 0 || slices.Contains(wanted, qosBandwidthLimitType)) {
		response.RuleTypes = append(response.RuleTypes,
			selectFields(map[string]string{"type": qosBandwidthLimitType}, requestedFields(query)))
	}
	writeJSON(w, http.StatusOK, response)
}

func writeQoSError(w http.ResponseWriter, policyID, ruleID string, err error) {
	var conflict *app.QoSRuleConflictError
	var inUse *app.QoSPolicyInUseError
	switch {
	case errors.As(err, &inUse):
		writeError(w, http.StatusConflict, "QosPolicyInUse", fmt.Sprintf(
			"QoS Policy %s is used by %s %s.", policyID, inUse.ObjectType, inUse.ObjectID))
	case errors.Is(err, app.ErrQoSPolicyUnshare):
		writeError(w, http.StatusConflict, "RbacPolicyInUse", fmt.Sprintf(
			"RBAC policy on object %s cannot be removed because other objects depend on it.\nDetails: project_id=*",
			policyID))
	case errors.Is(err, app.ErrQoSPolicyNotFound):
		writeError(w, http.StatusNotFound, "QosPolicyNotFound",
			fmt.Sprintf("QoS policy %s could not be found.", policyID))
	case errors.Is(err, app.ErrQoSRuleNotFound):
		writeError(w, http.StatusNotFound, "QosRuleNotFound",
			fmt.Sprintf("QoS rule %s for policy %s could not be found.", ruleID, policyID))
	case errors.As(err, &conflict):
		writeError(w, http.StatusConflict, "QoSRulesConflict", fmt.Sprintf(
			"Rule %s conflicts with rule %s which already exists in QoS Policy %s.",
			qosBandwidthLimitType, conflict.RuleID, policyID))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
