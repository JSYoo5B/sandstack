package network

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	ownership, err := readRBACOwnership(fields)
	if err != nil {
		return app.RBACPolicyCreate{}, "", err
	}
	owner, fault := c.resourceOwner(projectID, ownership)
	if fault != nil {
		return app.RBACPolicyCreate{}, "", rbacRequestError{kind: fault.kind, message: fault.message}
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
	raw, ok := fields["object_type"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return app.RBACPolicyCreate{}, "", rbacBadRequest(
			"Failed to parse request. Required attribute 'object_type' not specified")
	}
	objectType, err := convertRBACObjectType(raw)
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

func readRBACOwnership(fields map[string]json.RawMessage) (requestOwnership, error) {
	var ownership requestOwnership
	for field, target := range map[string]**string{"project_id": &ownership.projectID, "tenant_id": &ownership.tenantID} {
		raw, ok := fields[field]
		if !ok {
			continue
		}
		var value string
		if !decodeCreateField(raw, &value) {
			return ownership, rbacBadRequest("Specifying 'project_id' other than the authenticated project in request " +
				"is not allowed for the current user.")
		}
		*target = &value
	}
	if ownership.projectID != nil && ownership.tenantID != nil && *ownership.projectID != *ownership.tenantID {
		return ownership, rbacBadRequest("'project_id' and 'tenant_id' do not match")
	}
	return ownership, nil
}

func convertRBACObjectType(raw json.RawMessage) (string, error) {
	var value string
	if !decodeCreateField(raw, &value) {
		return "", rbacInvalidInput("'%s' is not a valid RBAC object type", pythonText(raw))
	}
	return convertRBACObjectTypeText(value)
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
