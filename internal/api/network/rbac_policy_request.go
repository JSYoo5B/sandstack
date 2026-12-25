package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const maxRBACActionLength = 255

var rbacPolicyAttributes = []string{
	"id", "object_type", "object_id", "target_tenant", "tenant_id", "action", "project_id",
}

var rbacObjectTypes = []string{
	"address_group", "address_scope", domain.RBACObjectNetwork, "qos_policy", "security_group", "subnetpool",
}

type rbacRequestError struct {
	kind    string
	message string
}

func (e rbacRequestError) Error() string {
	return e.message
}

var errRBACObjectTypeFault = errors.New("object_type is not a string")

func rbacBadRequest(format string, args ...any) error {
	return rbacRequestError{kind: "HTTPBadRequest", message: fmt.Sprintf(format, args...)}
}

func rbacInvalidInput(format string, args ...any) error {
	return rbacRequestError{
		kind:    "InvalidInput",
		message: "Invalid input for operation: " + fmt.Sprintf(format, args...) + ".",
	}
}

func readRBACPolicyFields(data []byte) (map[string]json.RawMessage, error) {
	if len(bytes.Trim(data, " \t\r\n")) == 0 {
		return nil, rbacBadRequest("Resource body required")
	}
	if !utf8.Valid(data) {
		return nil, rbacBadRequest("Body contains invalid data")
	}
	envelope, err := readObject(data)
	if err != nil {
		return nil, rbacBadRequest("Body contains invalid data")
	}
	raw, ok := envelope["rbac_policy"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, rbacBadRequest("Unable to find 'rbac_policy' in request body")
	}
	if _, bulk := envelope["rbac_policies"]; bulk {
		return nil, rbacBadRequest("SandStack does not support bulk RBAC policy creation.")
	}
	fields, err := readObject(raw)
	if err != nil {
		return nil, rbacBadRequest("Object 'rbac_policy' contains invalid data")
	}
	var unknown []string
	for field := range fields {
		if !slices.Contains(rbacPolicyAttributes, field) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return nil, rbacBadRequest("Unrecognized attribute(s) '%s'", strings.Join(unknown, ", "))
	}
	return fields, nil
}

// parseCreateRBACPolicy also returns the project that will own the policy.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L25-L31
func (c policyCaller) parseCreateRBACPolicy(data []byte, projectID string) (app.RBACPolicyCreate, string, error) {
	fields, err := readRBACPolicyFields(data)
	if err != nil {
		return app.RBACPolicyCreate{}, "", err
	}
	owner, ownerValue, err := c.rbacOwner(fields, projectID)
	if err != nil {
		return app.RBACPolicyCreate{}, "", err
	}
	if _, ok := fields["id"]; ok {
		return app.RBACPolicyCreate{}, "", rbacBadRequest("Attribute 'id' not allowed in POST")
	}
	for _, required := range []string{"object_id", "target_tenant", "action"} {
		if _, ok := fields[required]; !ok {
			return app.RBACPolicyCreate{}, "", rbacBadRequest(
				"Failed to parse request. Required attribute '%s' not specified", required)
		}
	}
	// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/rbac.py#L34-L39
	raw := fields["object_type"]
	var typeName string
	if len(raw) == 0 || isNull(raw) || json.Unmarshal(raw, &typeName) != nil {
		return app.RBACPolicyCreate{}, "", errRBACObjectTypeFault
	}
	objectType, err := convertRBACObjectTypeText(typeName)
	if err != nil {
		return app.RBACPolicyCreate{}, "", err
	}
	if !app.SupportsRBACObject(objectType) {
		return app.RBACPolicyCreate{}, "", rbacInvalidInput("'%s' is not a valid RBAC object type", pythonText(raw))
	}
	var objectID string
	if !decodeCreateField(fields["object_id"], &objectID) || !uuidLike(objectID) {
		return app.RBACPolicyCreate{}, "", rbacBadRequest(
			"Invalid input for object_id. Reason: '%s' is not a valid UUID.", pythonText(fields["object_id"]))
	}
	target, err := parseRBACTarget(fields["target_tenant"])
	if err != nil {
		return app.RBACPolicyCreate{}, "", err
	}
	if ownerValue != nil {
		if err := checkStringAttribute("tenant_id", ownerValue); err != nil {
			return app.RBACPolicyCreate{}, "", err
		}
	}
	var action string
	if !decodeCreateField(fields["action"], &action) {
		return app.RBACPolicyCreate{}, "", rbacBadRequest(
			"Invalid input for action. Reason: '%s' is not a valid string.", pythonText(fields["action"]))
	}
	if utf8.RuneCountInString(action) > maxRBACActionLength {
		return app.RBACPolicyCreate{}, "", rbacBadRequest(
			"Invalid input for action. Reason: '%s' exceeds maximum length of %d.", action, maxRBACActionLength)
	}
	return app.RBACPolicyCreate{
		ObjectType: objectType, ObjectID: objectID, TargetProject: target, Action: action,
	}, owner, nil
}

// parseUpdateRBACPolicy returns an empty target when the request names none.
func parseUpdateRBACPolicy(data []byte) (string, error) {
	fields, err := readRBACPolicyFields(data)
	if err != nil {
		return "", err
	}
	project, hasProject := fields["project_id"]
	tenant, hasTenant := fields["tenant_id"]
	if hasProject && hasTenant && !populateProjectInfo(map[string]json.RawMessage{
		"project_id": project, "tenant_id": tenant,
	}) {
		return "", rbacBadRequest("'project_id' and 'tenant_id' do not match")
	}
	for _, attribute := range rbacPolicyAttributes {
		if _, ok := fields[attribute]; ok && attribute != "target_tenant" {
			return "", rbacBadRequest("Cannot update read-only attribute %s", attribute)
		}
	}
	raw, ok := fields["target_tenant"]
	if !ok {
		return "", nil
	}
	return parseRBACTarget(raw)
}

func (c policyCaller) rbacOwner(
	fields map[string]json.RawMessage, projectID string,
) (string, json.RawMessage, error) {
	raw, ok := fields["project_id"]
	tenant, hasTenant := fields["tenant_id"]
	switch {
	case !ok && !hasTenant:
		return projectID, nil, nil
	case !ok:
		raw = tenant
	case hasTenant:
		var first, second any
		if json.Unmarshal(raw, &first) != nil || json.Unmarshal(tenant, &second) != nil ||
			!reflect.DeepEqual(first, second) {
			return "", nil, rbacBadRequest("'project_id' and 'tenant_id' do not match")
		}
	}
	var owner string
	if decodeCreateField(raw, &owner) && owner == projectID {
		return owner, nil, nil
	}
	if !c.admin() {
		return "", nil, rbacBadRequest("Specifying 'project_id' other than the authenticated project in request " +
			"is not allowed for the current user.")
	}
	return owner, raw, nil
}

func convertRBACObjectTypeText(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(rbacObjectTypes, normalized) {
		return "", rbacInvalidInput("'%s' is not a valid RBAC object type", value)
	}
	return normalized, nil
}

func parseRBACTarget(raw json.RawMessage) (string, error) {
	var target string
	if !decodeCreateField(raw, &target) ||
		(target != domain.RBACTargetAllProjects && !uuidLike(target)) {
		return "", rbacInvalidInput("'%s' is not a valid target project ID; expected a UUID or '*'", pythonText(raw))
	}
	return target, nil
}

func uuidLike(value string) bool {
	normalized := strings.ReplaceAll(value, "urn:", "")
	normalized = strings.ReplaceAll(normalized, "uuid:", "")
	normalized = strings.Trim(normalized, "{}")
	normalized = strings.ToLower(strings.ReplaceAll(normalized, "-", ""))
	if len(normalized) != 32 {
		return false
	}
	for _, r := range normalized {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
