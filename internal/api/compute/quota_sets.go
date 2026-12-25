package compute

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	quotaNetworkMicroversion = 36
	quotaClassMicroversion   = 50
	personalityMicroversion  = 57
	maxQuotaClassNameLength  = 255
)

var (
	quotaPattern = anchoredPattern("^-?[0-9]+$", `^-?[0-9]+$`)
	quotaLimit   = schema{
		typeRule("integer", "string"),
		patternRule(quotaPattern),
		minimumRule(-1, "-1"),
		maximumRule(0x7FFFFFFF, "2147483647"),
	}
	quotaSchemaResources = []string{
		appcompute.QuotaInstances, appcompute.QuotaCores, appcompute.QuotaRAM, appcompute.QuotaFloatingIPs,
		appcompute.QuotaFixedIPs, appcompute.QuotaMetadataItems, appcompute.QuotaKeyPairs,
		appcompute.QuotaSecurityGroups, appcompute.QuotaSecurityGroupRules, appcompute.QuotaInjectedFiles,
		appcompute.QuotaInjectedFileContentBytes, appcompute.QuotaInjectedFilePathBytes,
		appcompute.QuotaServerGroups, appcompute.QuotaServerGroupMembers,
	}
	networkQuotas = []string{
		appcompute.QuotaFixedIPs, appcompute.QuotaFloatingIPs,
		appcompute.QuotaSecurityGroupRules, appcompute.QuotaSecurityGroups,
	}
	serverGroupQuotas = []string{appcompute.QuotaServerGroups, appcompute.QuotaServerGroupMembers}
	personalityQuotas = []string{
		appcompute.QuotaInjectedFiles, appcompute.QuotaInjectedFileContentBytes, appcompute.QuotaInjectedFilePathBytes,
	}
)

func removedQuotas(version microversion, networkVersion int) []string {
	var removed []string
	if version.atLeast(networkVersion) {
		removed = append(removed, networkQuotas...)
	}
	if version.atLeast(personalityMicroversion) {
		removed = append(removed, personalityQuotas...)
	}
	return removed
}

func quotaSchemaProperties(removed []string) []string {
	return slices.DeleteFunc(slices.Clone(quotaSchemaResources), func(resource string) bool {
		return slices.Contains(removed, resource)
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_sets.py#L19-L81
func quotaSetUpdateSchema(version microversion) schema {
	resources := quotaSchemaProperties(removedQuotas(version, quotaNetworkMicroversion))
	properties := make([]property, 0, len(resources)+1)
	names := make([]string, 0, len(resources)+1)
	for _, resource := range resources {
		properties = append(properties, property{resource, quotaLimit})
		names = append(names, resource)
	}
	properties = append(properties, property{"force", booleanParameter})
	names = append(names, "force")
	return envelopeSchema("quota_set", schema{typeRule("object"), propertiesRule(properties...), closedRule(names...)})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_classes.py#L19-L39
func quotaClassUpdateSchema(version microversion) schema {
	resources := quotaSchemaProperties(removedQuotas(version, quotaClassMicroversion))
	properties := make([]property, len(resources))
	for i, resource := range resources {
		properties[i] = property{resource, quotaLimit}
	}
	return envelopeSchema("quota_class_set", schema{
		typeRule("object"), propertiesRule(properties...), closedRule(resources...),
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L54-L84
func hiddenQuotaClassKeys(version microversion) []string {
	if version.atLeast(quotaClassMicroversion) {
		return removedQuotas(version, quotaClassMicroversion)
	}
	return serverGroupQuotas
}

type jsonField struct {
	key   string
	value any
}

type orderedObject []jsonField

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, field := range o {
		if i > 0 {
			out.WriteByte(',')
		}
		key, _ := json.Marshal(field.key)
		value, err := json.Marshal(field.value)
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func quotaView[T any](id *string, values map[string]T, hidden []string) orderedObject {
	var view orderedObject
	if id != nil {
		view = append(view, jsonField{"id", *id})
	}
	for _, resource := range appcompute.QuotaResources {
		if !slices.Contains(hidden, resource) {
			view = append(view, jsonField{resource, values[resource]})
		}
	}
	return view
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L109-L115
func hiddenQuotaSetKeys(version microversion) []string {
	return removedQuotas(version, quotaNetworkMicroversion)
}

func writeQuotaSet[T any](w http.ResponseWriter, id *string, values map[string]T, version microversion) {
	writeJSON(w, http.StatusOK, orderedObject{{"quota_set", quotaView(id, values, hiddenQuotaSetKeys(version))}})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L128-L129
func parsedQueryUser(r *http.Request) string {
	for _, value := range stdlibQuery(r)["user_id"] {
		if value != "" {
			return value
		}
	}
	return ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L147
func lastQueryUser(r *http.Request) string {
	values := webob.Query(r.URL.RawQuery)["user_id"]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/identity.py#L26-L64
func (h handler) verifyQuotaProject(w http.ResponseWriter, scope requestScope, projectID string) bool {
	if scope.admin && !h.projectExists(projectID) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Project ID "+projectID+" is not a valid project.")
		return false
	}
	return true
}

func (h handler) authorizeQuotaSet(w http.ResponseWriter, r *http.Request, scope requestScope, action string) (string, bool) {
	projectID := pathParam(r, "quotaProjectID")
	if !h.authorize(w, scope, "os_compute_api:os-quota-sets:"+action, policy.Target{"project_id": projectID}) {
		return "", false
	}
	return projectID, action == "delete" || h.verifyQuotaProject(w, scope, projectID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L117-L134
func (h handler) showQuotaSet(w http.ResponseWriter, r *http.Request, scope requestScope) {
	projectID, ok := h.authorizeQuotaSet(w, r, scope, "show")
	if !ok {
		return
	}
	writeQuotaSet(w, &projectID, h.service.QuotaSet(projectID, parsedQueryUser(r)), scope.version)
}

type quotaDetailBody struct {
	Limit    int `json:"limit"`
	InUse    int `json:"in_use"`
	Reserved int `json:"reserved"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L136-L152
func (h handler) showQuotaSetDetail(w http.ResponseWriter, r *http.Request, scope requestScope) {
	projectID, ok := h.authorizeQuotaSet(w, r, scope, "detail")
	if !ok {
		return
	}
	detail := map[string]quotaDetailBody{}
	for resource, usage := range h.service.QuotaDetail(projectID, lastQueryUser(r)) {
		detail[resource] = quotaDetailBody{Limit: usage.Limit, InUse: usage.InUse}
	}
	writeQuotaSet(w, &projectID, detail, scope.version)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L220-L234
func (h handler) showQuotaSetDefaults(w http.ResponseWriter, r *http.Request, scope requestScope) {
	projectID, ok := h.authorizeQuotaSet(w, r, scope, "defaults")
	if !ok {
		return
	}
	writeQuotaSet(w, &projectID, h.service.QuotaDefaults(), scope.version)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L154-L218
func (h handler) updateQuotaSet(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "quota set")
	if !ok || !validateNovaBody(w, body, quotaSetUpdateSchema(scope.version)) || refuseUndecodableQuery(w, r) {
		return
	}
	projectID, ok := h.authorizeQuotaSet(w, r, scope, "update")
	if !ok {
		return
	}
	fields := body.fields["quota_set"]
	force := false
	if value, ok := fields.field("force"); ok {
		force = value.flag || (value.kind == pyString && pythonTrue(value.text))
	}
	limits, err := h.service.UpdateQuotaSet(projectID, parsedQueryUser(r), quotaValues(fields, "force"), force)
	if errors.Is(err, appcompute.ErrInvalidQuotaLimit) {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	writeQuotaSet(w, nil, limits, scope.version)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L236-L257
func (h handler) deleteQuotaSet(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	projectID, ok := h.authorizeQuotaSet(w, r, scope, "delete")
	if !ok {
		return
	}
	h.service.DeleteQuotaSet(projectID, parsedQueryUser(r))
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusAccepted)
}

func quotaValues(fields pyValue, skip string) []appcompute.QuotaValue {
	var values []appcompute.QuotaValue
	for _, key := range fields.keys {
		if key == skip {
			continue
		}
		value := fields.fields[key]
		limit := int(value.number)
		if value.kind == pyString {
			limit, _ = strconv.Atoi(strings.TrimSpace(value.text))
		}
		values = append(values, appcompute.QuotaValue{Resource: key, Limit: limit})
	}
	return values
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L89-L107
func (h handler) showQuotaClass(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-quota-class-sets:show", policy.Target{}) {
		return
	}
	class := pathParam(r, "quotaClass")
	writeJSON(w, http.StatusOK, orderedObject{
		{"quota_class_set", quotaView(&class, h.service.QuotaClass(class), hiddenQuotaClassKeys(scope.version))},
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L109-L152
func (h handler) updateQuotaClass(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "quota class set")
	if !ok || !validateNovaBody(w, body, quotaClassUpdateSchema(scope.version)) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-quota-class-sets:update", policy.Target{}) {
		return
	}
	class := pathParam(r, "quotaClass")
	if length := utf8.RuneCountInString(class); length > maxQuotaClassNameLength {
		writeFault(w, http.StatusBadRequest, "badRequest", fmt.Sprintf(
			"quota_class_name has %d characters, more than %d.", length, maxQuotaClassNameLength))
		return
	}
	limits := h.service.UpdateQuotaClass(class, quotaValues(body.fields["quota_class_set"], ""))
	writeJSON(w, http.StatusOK, orderedObject{{"quota_class_set", quotaView(nil, limits, hiddenQuotaClassKeys(scope.version))}})
}
