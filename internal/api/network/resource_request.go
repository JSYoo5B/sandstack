package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

type resourceRequestError struct {
	kind    string
	message string
}

func (e *resourceRequestError) Error() string { return e.message }

func badResourceRequest(format string, args ...any) *resourceRequestError {
	return &resourceRequestError{kind: "HTTPBadRequest", message: fmt.Sprintf(format, args...)}
}

func invalidResourceInput(format string, args ...any) *resourceRequestError {
	return &resourceRequestError{
		kind: "InvalidInput", message: "Invalid input for operation: " + fmt.Sprintf(format, args...) + ".",
	}
}

func invalidAttribute(attribute, reason string) *resourceRequestError {
	return badResourceRequest("Invalid input for %s. Reason: %s.", attribute, reason)
}

func writeResourceRequestError(w http.ResponseWriter, err *resourceRequestError) {
	writeError(w, http.StatusBadRequest, err.kind, err.message)
}

type resourceAttributes struct {
	resource string
	fields   map[string]json.RawMessage
}

func readResourceAttributes(
	data []byte, resource string, known []string,
) (resourceAttributes, *resourceRequestError) {
	if len(bytes.TrimSpace(data)) == 0 {
		return resourceAttributes{}, badResourceRequest("Resource body required")
	}
	envelope, err := readObject(data)
	if err != nil {
		return resourceAttributes{}, badResourceRequest("Body contains invalid data")
	}
	value, found := envelope[resource]
	if !found || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return resourceAttributes{}, badResourceRequest("Unable to find '%s' in request body", resource)
	}
	fields, err := readObject(value)
	if err != nil {
		return resourceAttributes{}, badResourceRequest("Object '%s' contains invalid data", resource)
	}
	if !populateProjectInfo(fields) {
		return resourceAttributes{}, badResourceRequest("'project_id' and 'tenant_id' do not match")
	}
	var unknown []string
	for field := range fields {
		if !slices.Contains(known, field) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return resourceAttributes{}, badResourceRequest("Unrecognized attribute(s) '%s'", strings.Join(unknown, ", "))
	}
	return resourceAttributes{resource: resource, fields: fields}, nil
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L25-L51
func populateProjectInfo(fields map[string]json.RawMessage) bool {
	project, hasProject := fields["project_id"]
	tenant, hasTenant := fields["tenant_id"]
	switch {
	case hasProject && !hasTenant:
		fields["tenant_id"] = project
	case hasTenant && !hasProject:
		fields["project_id"] = tenant
	case hasProject:
		var first, second any
		return json.Unmarshal(project, &first) == nil && json.Unmarshal(tenant, &second) == nil &&
			reflect.DeepEqual(first, second)
	}
	return true
}

func (a resourceAttributes) has(field string) bool {
	_, found := a.fields[field]
	return found
}

func (a resourceAttributes) require(fields ...string) *resourceRequestError {
	for _, field := range fields {
		if !a.has(field) {
			return badResourceRequest("Failed to parse request. Required attribute '%s' not specified", field)
		}
	}
	return nil
}

func (a resourceAttributes) rejectReadOnly(fields ...string) *resourceRequestError {
	for _, field := range fields {
		if a.has(field) {
			return badResourceRequest("Cannot update read-only attribute %s", field)
		}
	}
	return nil
}

func (a resourceAttributes) ownership() (requestOwnership, *resourceRequestError) {
	var ownership requestOwnership
	for field, target := range map[string]**string{"project_id": &ownership.projectID, "tenant_id": &ownership.tenantID} {
		value, found := a.fields[field]
		if !found {
			continue
		}
		var text string
		if json.Unmarshal(value, &text) != nil {
			text = pythonText(value)
			ownership.malformed = text
		}
		*target = &text
		ownership.null = ownership.null || isNull(value)
	}
	if ownership.projectID != nil && ownership.tenantID != nil && *ownership.projectID != *ownership.tenantID {
		return requestOwnership{}, badResourceRequest("'project_id' and 'tenant_id' do not match")
	}
	ownership.attribute = a.ownerAttribute()
	return ownership, nil
}

func (a resourceAttributes) ownerAttribute() string {
	if a.resource == "address_group" || a.resource == portForwardingResource {
		return "project_id"
	}
	return "tenant_id"
}

func (c policyCaller) resourceOwner(projectID string, ownership requestOwnership) (string, *resourceRequestError) {
	requested := ownership.projectID
	if requested == nil {
		requested = ownership.tenantID
	}
	if requested == nil || *requested == projectID {
		return projectID, nil
	}
	if !c.admin() {
		return "", badResourceRequest("Specifying 'project_id' other than the authenticated project " +
			"in request is not allowed for the current user.")
	}
	return *requested, ownership.checkValue()
}

func (c policyCaller) admin() bool {
	return app.IsAdmin(c.credentials)
}

func (c policyCaller) floatingIPAccess() app.FloatingIPAccess {
	return app.FloatingIPAccess{Admin: c.admin(), AllProjects: c.global}
}

func (c policyCaller) appCaller() app.Caller {
	return app.Caller{ProjectID: c.credentials.ProjectID, Admin: c.admin()}
}

func (a resourceAttributes) string(field string, value *string, nonEmpty bool, maxLength int) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	if json.Unmarshal(raw, value) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", pythonText(raw)))
	}
	if maxLength > 0 && len([]rune(*value)) > maxLength {
		return invalidAttribute(field, fmt.Sprintf("'%s' exceeds maximum length of %d", *value, maxLength))
	}
	if nonEmpty && strings.TrimSpace(*value) == "" {
		return invalidAttribute(field, fmt.Sprintf("'%s' Blank strings are not permitted", *value))
	}
	if !validResourceName(*value) {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", *value))
	}
	return nil
}

func (a resourceAttributes) integer(field string, target **int, nonNegative bool) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	value, ok := pythonInteger(raw)
	if !ok {
		return invalidResourceInput("'%s' is not an integer", pythonText(raw))
	}
	if nonNegative && value < 0 {
		return invalidAttribute(field, fmt.Sprintf("'%d' should be non-negative", value))
	}
	*target = &value
	return nil
}

func pythonInteger(raw json.RawMessage) (int, bool) {
	var number json.Number
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte(`"`)) && json.Unmarshal(raw, &number) == nil {
		if value, err := strconv.Atoi(number.String()); err == nil {
			return value, true
		}
		if value, err := number.Float64(); err == nil && value > -1e15 && value < 1e15 {
			return int(value), true
		}
		return 0, false
	}
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		if flag {
			return 1, true
		}
		return 0, true
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		value, err := strconv.Atoi(strings.TrimSpace(text))
		return value, err == nil
	}
	return 0, false
}

func (a resourceAttributes) boolean(field string, target **bool) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	switch strings.ToLower(pythonText(raw)) {
	case "1", "t", "true", "on", "y", "yes":
		value := true
		*target = &value
	case "0", "f", "false", "off", "n", "no":
		value := false
		*target = &value
	default:
		return invalidResourceInput("'%s' cannot be converted to boolean", pythonText(raw))
	}
	return nil
}

func (a resourceAttributes) uuidOrNone(field string, target **string) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	empty := ""
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		*target = &empty
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || !uuids.IsLike(text) {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid UUID", pythonText(raw)))
	}
	text = strings.ToLower(text)
	*target = &text
	return nil
}

func (a resourceAttributes) subnetList(field string) ([]netip.Prefix, *resourceRequestError) {
	raw := a.fields[field]
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, invalidAttribute(field, fmt.Sprintf("'%s' is not a list", pythonText(raw)))
	}
	var duplicates []string
	seen := map[string]bool{}
	for _, item := range items {
		key := pythonRepr(item)
		if seen[key] && !slices.Contains(duplicates, pythonText(item)) {
			duplicates = append(duplicates, pythonText(item))
		}
		seen[key] = true
	}
	if len(duplicates) > 0 {
		return nil, invalidAttribute(field, fmt.Sprintf("Duplicate items in the list: '%s'", strings.Join(duplicates, ", ")))
	}
	prefixes := make([]netip.Prefix, 0, len(items))
	for _, item := range items {
		prefix, ok := parseSubnetText(item)
		if !ok {
			return nil, invalidAttribute(field, fmt.Sprintf("'%s' is not a valid IP subnet", pythonText(item)))
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func parseSubnetText(raw json.RawMessage) (netip.Prefix, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil || strings.TrimSpace(text) != text {
		return netip.Prefix{}, false
	}
	prefix, err := netip.ParsePrefix(text)
	if err != nil || prefix.Addr().Zone() != "" || (prefix.Addr().Is4() && prefix.String() != text) {
		return netip.Prefix{}, false
	}
	return prefix, true
}

func (o requestOwnership) checkValue() *resourceRequestError {
	attribute := o.attribute
	if attribute == "" {
		attribute = "tenant_id"
	}
	if o.malformed != "" {
		return invalidAttribute(attribute, fmt.Sprintf("'%s' is not a valid string", o.malformed))
	}
	if o.null {
		return invalidAttribute(attribute, "'None' is not a valid string")
	}
	for _, value := range []*string{o.tenantID, o.projectID} {
		if value != nil && utf8.RuneCountInString(*value) > maxResourceNameLength {
			return invalidAttribute(attribute,
				fmt.Sprintf("'%s' exceeds maximum length of %d", *value, maxResourceNameLength))
		}
	}
	return nil
}
