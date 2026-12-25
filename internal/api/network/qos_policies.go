package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	qosPolicyIDField = "qos_policy_id"
	qosPoliciesPath  = Path + "/qos/policies"
)

var qosDSCPMarks = []int{0, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 28, 30, 32, 34, 36, 38, 40, 44, 46, 48, 56}

// qosRuleKind describes the wire shape of one rule type.
type qosRuleKind struct {
	name     string
	fields   []string
	required string
	aliased  bool
}

var qosRuleKinds = []qosRuleKind{
	{
		name:     domain.QoSRuleBandwidthLimit,
		fields:   []string{"id", "max_kbps", "max_burst_kbps", "direction"},
		required: "max_kbps",
		aliased:  true,
	},
	{name: domain.QoSRuleDSCPMarking, fields: []string{"id", "dscp_mark"}, required: "dscp_mark", aliased: true},
	{
		name:     domain.QoSRuleMinimumBandwidth,
		fields:   []string{"id", "min_kbps", "direction"},
		required: "min_kbps",
		aliased:  true,
	},
	{
		name:     domain.QoSRuleMinimumPacketRate,
		fields:   []string{"id", "min_kpps", "direction"},
		required: "min_kpps",
		aliased:  true,
	},
	{
		name:     domain.QoSRulePacketRateLimit,
		fields:   []string{"id", "max_kpps", "max_burst_kpps", "direction"},
		required: "max_kpps",
	},
}

func (k qosRuleKind) member() string     { return k.name + "_rule" }
func (k qosRuleKind) collection() string { return k.name + "_rules" }
func (k qosRuleKind) action(verb string) string {
	return verb + "_policy_" + k.member()
}

var qosPolicyFields = []string{
	"id", "name", "description", "shared", "project_id", "tenant_id", "rules", "tags",
	"created_at", "updated_at", "revision_number", "is_default", "tags-any", "not-tags", "not-tags-any",
}

type qosPolicyBody struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Shared      bool             `json:"shared"`
	ProjectID   string           `json:"project_id"`
	TenantID    string           `json:"tenant_id"`
	Rules       []map[string]any `json:"rules"`
	Tags        []string         `json:"tags"`
	IsDefault   bool             `json:"is_default"`
	standardAttributesBody
}

type qosPolicyResponse struct {
	Policy qosPolicyBody `json:"policy"`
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
	return &app.QoSAttachment{PolicyID: *id, ProjectID: projectID, AllProjects: c.global, Admin: c.admin()}
}

// bindGateway describes the caller to a gateway change. A removal needs access to
// the QoS policy that the gateway already has.
func (c policyCaller) bindGateway(projectID string, gateway *app.RouterGatewayUpdate) {
	gateway.AllNetworks = c.global
	switch {
	case gateway.QoS != nil:
		gateway.QoS = c.qosAttachment(projectID, &gateway.QoS.PolicyID)
	case gateway.NetworkID == "":
		empty := ""
		gateway.QoS = c.qosAttachment(projectID, &empty)
	}
}

func writeQoSRuleUnsupportedError(w http.ResponseWriter, err error) bool {
	var unsupported *app.QoSRuleUnsupportedError
	if !errors.As(err, &unsupported) {
		return false
	}
	if unsupported.NetworkID != "" {
		writeError(w, http.StatusConflict, "QosRuleNotSupportedByNetwork", fmt.Sprintf(
			"Rule %s is not supported by network %s", unsupported.RuleType, unsupported.NetworkID))
		return true
	}
	writeError(w, http.StatusConflict, "QosRuleNotSupported", fmt.Sprintf(
		"Rule %s is not supported by port %s", unsupported.RuleType, unsupported.PortID))
	return true
}

func writeQoSAttachmentError(w http.ResponseWriter, err error) bool {
	if writeQoSRuleUnsupportedError(w, err) {
		return true
	}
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

// presentQoSPolicy hides the default mark of another project's policy from a
// caller without global access, as the upstream project-scoped lookup does.
func (h handler) presentQoSPolicy(r *http.Request, projectID string, item domain.QoSPolicy) qosPolicyBody {
	item.IsDefault = item.IsDefault && (item.ProjectID == projectID || h.policyCaller(r).global)
	return describeQoSPolicy(item, h.service.QoSPolicyShared(projectID, item.ID))
}

func describeQoSPolicy(item domain.QoSPolicy, shared bool) qosPolicyBody {
	rules := []map[string]any{}
	for _, rule := range item.Rules {
		rules = append(rules, describePolicyRule(item.ID, rule))
	}
	return qosPolicyBody{
		ID: item.ID, Name: item.Name, Description: item.Description, Shared: shared,
		ProjectID: item.ProjectID, TenantID: item.ProjectID, Rules: rules, Tags: describeTags(item.Tags),
		IsDefault:              item.IsDefault,
		standardAttributesBody: describeStandardAttributes(item.StandardAttributes),
	}
}

func describePolicyRule(policyID string, rule domain.QoSRule) map[string]any {
	body := describeQoSRule(rule)
	body["qos_policy_id"], body["type"] = policyID, rule.Type
	return body
}

func describeQoSRule(rule domain.QoSRule) map[string]any {
	switch rule.Type {
	case domain.QoSRuleDSCPMarking:
		return map[string]any{"id": rule.ID, "dscp_mark": rule.DSCPMark}
	case domain.QoSRuleMinimumPacketRate:
		return map[string]any{"id": rule.ID, "min_kpps": rule.MinKPPS, "direction": rule.Direction}
	case domain.QoSRulePacketRateLimit:
		return map[string]any{
			"id": rule.ID, "max_kpps": rule.MaxKPPS, "max_burst_kpps": rule.MaxBurstKPPS,
			"direction": rule.Direction,
		}
	case domain.QoSRuleMinimumBandwidth:
		return map[string]any{"id": rule.ID, "min_kbps": rule.MinKBps, "direction": rule.Direction}
	default:
		return map[string]any{
			"id": rule.ID, "max_kbps": rule.MaxKBps, "max_burst_kbps": rule.MaxBurstKBps,
			"direction": rule.Direction,
		}
	}
}

func (h handler) registerQoS(router chi.Router) {
	router.Get(Path+"/qos/rule-types", h.withProject(h.listQoSRuleTypes))
	router.Get(Path+"/qos/rule-types/{ruleType}", h.withProject(h.showQoSRuleType))
	router.Get(qosPoliciesPath, h.withProject(h.listQoSPolicies))
	router.Post(qosPoliciesPath, h.withProject(h.createQoSPolicy))
	router.Get(qosPoliciesPath+"/{policyID}", h.withProject(h.showQoSPolicy))
	router.Put(qosPoliciesPath+"/{policyID}", h.withProject(h.updateQoSPolicy))
	router.Delete(qosPoliciesPath+"/{policyID}", h.withProject(h.deleteQoSPolicy))
	for _, kind := range qosRuleKinds {
		rules := qosPoliciesPath + "/{policyID}/" + kind.collection()
		router.Get(rules, h.withProject(h.listQoSRules(kind)))
		router.Post(rules, h.withProject(h.createQoSRule(kind)))
		router.Get(rules+"/{ruleID}", h.withProject(h.showQoSRule(kind)))
		router.Put(rules+"/{ruleID}", h.withProject(h.updateQoSRule(kind)))
		router.Delete(rules+"/{ruleID}", h.withProject(h.deleteQoSRule(kind)))
		if kind.aliased {
			h.registerQoSRuleAlias(router, kind)
		}
	}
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
	for _, field := range []string{
		"id", "rules", "tags", "created_at", "updated_at", "revision_number", "tags-any", "not-tags", "not-tags-any",
	} {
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
	if err := ownership.checkValue(); err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	var isDefault *bool
	if err := attributes.boolean("is_default", &isDefault); err != nil {
		return app.QoSPolicyCreate{}, requestOwnership{}, err
	}
	request.IsDefault = isDefault != nil && *isDefault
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
		"tags-any", "not-tags", "not-tags-any",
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
	if err := attributes.boolean("is_default", &changes.IsDefault); err != nil {
		return app.QoSPolicyUpdate{}, err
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

func parseQoSRule(data []byte, kind qosRuleKind, create bool) (app.QoSRuleUpdate, *resourceRequestError) {
	var rule app.QoSRuleUpdate
	attributes, err := readResourceAttributes(data, kind.member(), kind.fields)
	if err != nil {
		return rule, err
	}
	if create {
		if attributes.has("id") {
			return rule, badResourceRequest("Attribute 'id' not allowed in POST")
		}
		if err := attributes.require(kind.required); err != nil {
			return rule, err
		}
	} else if err := attributes.rejectReadOnly("id"); err != nil {
		return rule, err
	}
	for field, target := range map[string]**int{
		"max_kbps": &rule.MaxKBps, "max_burst_kbps": &rule.MaxBurstKBps, "min_kbps": &rule.MinKBps,
		"max_kpps": &rule.MaxKPPS, "max_burst_kpps": &rule.MaxBurstKPPS, "min_kpps": &rule.MinKPPS,
	} {
		if err := attributes.qosRate(field, target); err != nil {
			return rule, err
		}
	}
	if err := attributes.integer("dscp_mark", &rule.DSCPMark, false); err != nil {
		return rule, err
	}
	if rule.DSCPMark != nil && !slices.Contains(qosDSCPMarks, *rule.DSCPMark) {
		return rule, invalidAttribute("dscp_mark", fmt.Sprintf("%d is not in valid_values", *rule.DSCPMark))
	}
	if raw, found := attributes.fields["direction"]; found {
		direction := pythonText(raw)
		anyAllowed := direction == domain.QoSDirectionAny &&
			strings.TrimPrefix(kind.name, "alias_") == domain.QoSRuleMinimumPacketRate
		if direction != domain.QoSDirectionIngress && direction != domain.QoSDirectionEgress && !anyAllowed {
			return rule, invalidAttribute("direction", direction+" is not in valid_values")
		}
		rule.Direction = &direction
	} else if create && kind.name != domain.QoSRuleDSCPMarking {
		direction := domain.QoSDirectionEgress
		rule.Direction = &direction
	}
	return rule, nil
}

func (h handler) createQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "QoS policy")
	if !ok {
		return
	}
	caller := h.policyCaller(r)
	var request app.QoSPolicyCreate
	var owner string
	plan := func(data []byte) bool {
		if caller.rejectForeignProject(w, data, "policy", projectID) {
			return false
		}
		var ownership requestOwnership
		var requestErr *resourceRequestError
		if request, ownership, requestErr = parseCreateQoSPolicy(data); requestErr == nil {
			owner, requestErr = caller.resourceOwner(projectID, ownership)
		}
		if requestErr != nil {
			writeResourceRequestError(w, requestErr)
			return false
		}
		return true
	}
	if failMisnamedBulk(w, data, "policy", plan) || !plan(data) {
		return
	}
	target := policy.Target{"project_id": owner, "tenant_id": owner, "shared": request.Shared}
	if !caller.authorizeCreate(w, "create_policy", nil, target) {
		return
	}
	if owner == "" {
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad QoS policy request: Must have \"policy_id\".")
		return
	}
	item, err := h.service.CreateQoSPolicy(owner, request)
	if err != nil {
		writeQoSError(w, "", "", err)
		return
	}
	writeJSON(w, http.StatusCreated, qosPolicyResponse{
		Policy: h.presentQoSPolicy(r, projectID, item),
	})
}

func (h handler) showQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	target, found := h.service.QoSPolicyTarget(projectID, policyID)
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
	}{Policy: selectFields(h.presentQoSPolicy(r, projectID, item), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) authorizeQoSPolicyChange(
	w http.ResponseWriter, r *http.Request, projectID, policyID, action string,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.QoSPolicyTarget(projectID, policyID)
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
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	policyID := pathParam(r, "policyID")
	acting, ok := h.authorizeQoSPolicyChange(w, r, projectID, policyID, "update_policy")
	if !ok {
		return
	}
	item, err := h.service.UpdateQoSPolicy(acting, policyID, changes, ifMatch)
	if err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	writeJSON(w, http.StatusOK, qosPolicyResponse{
		Policy: h.presentQoSPolicy(r, projectID, item),
	})
}

func (h handler) deleteQoSPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	policyID := pathParam(r, "policyID")
	acting, ok := h.authorizeQoSPolicyChange(w, r, projectID, policyID, "delete_policy")
	if !ok {
		return
	}
	if err := h.service.DeleteQoSPolicy(acting, policyID, ifMatch); err != nil {
		writeQoSError(w, policyID, "", err)
		return
	}
	writeNoContent(w)
}

// qosRuleTarget carries the owner of the parent policy, which the rule
// policies check instead of an owner of the rule.
func (h handler) qosRuleTarget(policyID string) (policy.Target, policy.Target, bool) {
	parent, found := h.service.QoSPolicyTarget("", policyID)
	owner := app.TargetOwner(parent)
	return parent, policy.Target{"ext_parent_policy_id": policyID, "ext_parent:project_id": owner}, found
}

func (h handler) createQoSRule(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		policyID := pathParam(r, "policyID")
		caller := h.policyCaller(r)
		parent, target, found := h.qosRuleTarget(policyID)
		acting := caller.acting(projectID, parent, found)
		serveCreate(h, w, r, createSteps[app.QoSRuleUpdate, domain.QoSRule, map[string]any]{
			label:      "QoS rule",
			resource:   kind.member(),
			collection: kind.collection(),
			plan: func(data []byte) (app.QoSRuleUpdate, bool) {
				request, requestErr := parseQoSRule(data, kind, true)
				if requestErr != nil {
					writeResourceRequestError(w, requestErr)
				}
				return request, requestErr == nil
			},
			authorize: func(app.QoSRuleUpdate) bool {
				if !found {
					writeQoSError(w, policyID, "", app.ErrQoSPolicyNotFound)
					return false
				}
				return caller.authorizeCreate(w, kind.action("create"), nil, target)
			},
			create: func(request app.QoSRuleUpdate) (domain.QoSRule, error) {
				return h.service.CreateQoSRule(acting, policyID, kind.name, request)
			},
			createAll: func(requests []app.QoSRuleUpdate) ([]domain.QoSRule, error) {
				return h.service.CreateQoSRules(acting, policyID, kind.name, requests)
			},
			fail: func(_ app.QoSRuleUpdate, _ domain.QoSRule, err error) {
				writeQoSError(w, policyID, "", err)
			},
			describe: func(_ app.QoSRuleUpdate, rule domain.QoSRule) map[string]any {
				return describeQoSRule(rule)
			},
			// Neutron strips the internal attributes from single creates only.
			describeBulk: func(_ app.QoSRuleUpdate, rule domain.QoSRule) map[string]any {
				return describePolicyRule(policyID, rule)
			},
		})
	}
}

func (h handler) showQoSRule(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
		caller := h.policyCaller(r)
		parent, target, found := h.qosRuleTarget(policyID)
		rule, err := h.service.GetQoSRule(caller.acting(projectID, parent, found), policyID, kind.name, ruleID)
		if err != nil {
			writeQoSError(w, policyID, ruleID, err)
			return
		}
		if !caller.authorizeShow(w, kind.action("get"), target) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			kind.member(): selectFields(describeQoSRule(rule), requestedFields(webob.Query(r.URL.RawQuery))),
		})
	}
}

func (h handler) authorizeQoSRuleChange(
	w http.ResponseWriter, r *http.Request, projectID string, kind qosRuleKind, verb string,
) (string, bool) {
	policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
	caller := h.policyCaller(r)
	parent, target, found := h.qosRuleTarget(policyID)
	acting := caller.acting(projectID, parent, found)
	if _, err := h.service.GetQoSRule(acting, policyID, kind.name, ruleID); err != nil {
		writeQoSError(w, policyID, ruleID, err)
		return "", false
	}
	return acting, caller.authorizeChange(w, kind.action(verb), kind.action("get"), nil, target)
}

func (h handler) updateQoSRule(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "QoS rule")
		if !ok {
			return
		}
		changes, requestErr := parseQoSRule(data, kind, false)
		if requestErr != nil {
			writeResourceRequestError(w, requestErr)
			return
		}
		acting, ok := h.authorizeQoSRuleChange(w, r, projectID, kind, "update")
		if !ok {
			return
		}
		policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
		w, ifMatch, ok := refuseRevisionMatch(w, r, kind.name+"_rules")
		if !ok {
			return
		}
		rule, err := h.service.UpdateQoSRule(acting, policyID, kind.name, ruleID, changes, ifMatch)
		if err != nil {
			writeQoSError(w, policyID, ruleID, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{kind.member(): describeQoSRule(rule)})
	}
}

func (h handler) deleteQoSRule(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !requireEmptyDeleteBody(w, r) {
			return
		}
		acting, ok := h.authorizeQoSRuleChange(w, r, projectID, kind, "delete")
		if !ok {
			return
		}
		policyID, ruleID := pathParam(r, "policyID"), pathParam(r, "ruleID")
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

func parseQoSListQuery(w http.ResponseWriter, r *http.Request, known ...string) (url.Values, bool) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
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
	query, ok := parseQoSListQuery(w, r,
		"id", "name", "description", "revision_number", "shared", "is_default", "project_id", "tenant_id", "rules",
		"tags", "tags-any", "not-tags", "not-tags-any")
	if !ok {
		return
	}
	filter := app.QoSPolicyListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		Revisions:  parseRevisionFilter(query),
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"],
		Tags: parseTagFilter(query),
	}
	if values := query["shared"]; len(values) > 0 {
		states, err := parseNativeBooleanFilters(values)
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			return
		}
		filter.Shared = states
	}
	// Upstream converts the is_default filter and then ignores it, because the
	// policy table has no such column.
	if _, err := parseNativeBooleanFilters(query["is_default"]); err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	options, ok := parseLegacyListOptions(w, query, qosPolicySortKeys...)
	if !ok {
		return
	}
	// The schema marks rules as a filter, but the policy object refuses it.
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/base.py#L298-L306
	if query.Has("rules") {
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: 'rules' is not supported for filtering.")
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page := h.service.ListQoSPoliciesPage(projectID, filter, options)
	var shown []string
	response := struct {
		Policies []any      `json:"policies"`
		Links    []pageLink `json:"policies_links,omitempty"`
	}{Policies: []any{}}
	for _, item := range page.Items {
		target, _ := h.service.QoSPolicyTarget(projectID, item.ID)
		if caller.allowed("get_policy", target) {
			shown = append(shown, item.ID)
			response.Policies = append(response.Policies,
				selectFields(h.presentQoSPolicy(r, projectID, item), fields))
		}
	}
	response.Links = h.shownLinks(r, qosPoliciesPath, shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) listQoSRules(kind qosRuleKind) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		query, ok := parseQoSListQuery(w, r, kind.fields...)
		if !ok {
			return
		}
		filter := app.QoSRuleListFilter{IDs: query["id"], Directions: query["direction"]}
		for field, target := range map[string]*[]int{
			"max_kbps": &filter.MaxKBps, "max_burst_kbps": &filter.MaxBursts,
			"min_kbps": &filter.MinKBps, "dscp_mark": &filter.DSCPMarks,
			"max_kpps": &filter.MaxKPPS, "max_burst_kpps": &filter.PPSBursts, "min_kpps": &filter.MinKPPS,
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
		// A policy holds at most one rule of a type, so a valid order never changes the list.
		options, ok := parseLegacyListOptions(w, query, kind.fields...)
		if !ok {
			return
		}
		policyID := pathParam(r, "policyID")
		caller := h.policyCaller(r)
		parent, target, found := h.qosRuleTarget(policyID)
		page, err := h.service.ListQoSRulesPage(
			caller.acting(projectID, parent, found), policyID, kind.name, filter, options)
		if err != nil {
			writeQoSError(w, policyID, "", err)
			return
		}
		items := []any{}
		fields := requestedFields(query)
		var shown []string
		if caller.allowed(kind.action("get"), target) {
			for _, rule := range page.Items {
				shown = append(shown, rule.ID)
				items = append(items, selectFields(describeQoSRule(rule), fields))
			}
		}
		response := map[string]any{kind.collection(): items}
		path := qosPoliciesPath + "/" + policyID + "/" + kind.collection()
		if links := h.shownLinks(r, path, shown); len(links) > 0 {
			response[kind.collection()+"_links"] = links
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func writeQoSError(w http.ResponseWriter, policyID, ruleID string, err error) {
	var conflict *app.QoSRuleConflictError
	var inUse *app.QoSPolicyInUseError
	var rates *app.QoSRateConflictError
	var hasDefault *app.QoSDefaultExistsError
	if writeQoSRuleUnsupportedError(w, err) {
		return
	}
	switch {
	case errors.As(err, &hasDefault):
		writeError(w, http.StatusConflict, "QoSPolicyDefaultAlreadyExists", fmt.Sprintf(
			"A default QoS policy exists for project %s.", hasDefault.ProjectID))
	case errors.As(err, &rates):
		writeError(w, http.StatusConflict, "QoSRuleParameterConflict", fmt.Sprintf(
			"Unable to add the rule with value %v to the policy %s as the existing rule of type %s has value %v.",
			rates.Value, policyID, rates.ExistingType, rates.ExistingValue))
	case errors.As(err, &inUse):
		writeError(w, http.StatusConflict, "QosPolicyInUse", fmt.Sprintf(
			"QoS Policy %s is used by %s %s.", policyID, inUse.ObjectType, inUse.ObjectID))
	case errors.Is(err, app.ErrRBACPolicyInUse):
		writeError(w, http.StatusConflict, "RbacPolicyInUse", fmt.Sprintf(
			"RBAC policy on object %s cannot be removed because other objects depend on it.\nDetails: %s",
			policyID, rbacSharingInUseDetail(policyID, err)))
	case errors.Is(err, app.ErrQoSPlacementUpdate):
		writeJSON(w, http.StatusNotImplemented, map[string]neutronError{"NotImplementedError": {
			Type:    "NotImplementedError",
			Message: "Cannot update QoS policies/rules backed by resources tracked in Placement",
		}})
	case errors.Is(err, app.ErrQoSPolicyNotFound):
		writeError(w, http.StatusNotFound, "QosPolicyNotFound",
			fmt.Sprintf("QoS policy %s could not be found.", policyID))
	case errors.Is(err, app.ErrQoSRuleNotFound):
		writeError(w, http.StatusNotFound, "QosRuleNotFound",
			fmt.Sprintf("QoS rule %s for policy %s could not be found.", ruleID, policyID))
	case errors.As(err, &conflict):
		writeError(w, http.StatusConflict, "QoSRulesConflict", fmt.Sprintf(
			"Rule %s conflicts with rule %s which already exists in QoS Policy %s.",
			conflict.RuleType, conflict.RuleID, policyID))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
