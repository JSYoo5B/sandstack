package network

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

type attributeSpec struct {
	name     string
	post     bool
	put      bool
	required bool
	check    func(field string, value json.RawMessage) error
}

// Unknown attributes are refused first, then read-only and missing ones in
// attribute order, and only then are values checked in the same order.
// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/attributes.py#L164-L237
func checkRequestAttributes(data []byte, resource string, specs []attributeSpec, create bool) error {
	known := make([]string, len(specs))
	for i, spec := range specs {
		known[i] = spec.name
	}
	attributes, requestErr := readResourceAttributes(data, resource, known)
	if requestErr != nil {
		return requestErr
	}
	attributes.populateProjectInfo()
	for _, spec := range specs {
		switch {
		case create && !spec.post && attributes.has(spec.name):
			return badResourceRequest("Attribute '%s' not allowed in POST", spec.name)
		case create && spec.required && !attributes.has(spec.name):
			return attributes.require(spec.name)
		case !create && !spec.put && attributes.has(spec.name):
			return badResourceRequest("Cannot update read-only attribute %s", spec.name)
		}
	}
	for _, spec := range specs {
		if value, found := attributes.fields[spec.name]; found && spec.check != nil {
			if err := spec.check(spec.name, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a resourceAttributes) populateProjectInfo() {
	for name, other := range map[string]string{"tenant_id": "project_id", "project_id": "tenant_id"} {
		if value, found := a.fields[name]; found && !a.has(other) {
			a.fields[other] = value
		}
	}
}

func readOnlyAttributes(names ...string) []attributeSpec {
	specs := make([]attributeSpec, len(names))
	for i, name := range names {
		specs[i] = attributeSpec{name: name}
	}
	return specs
}

// Neutron declares the tag filters of every taggable resource as attributes too.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L60-L69
var (
	tagAttributes       = []string{"tags", "tags-any", "not-tags", "not-tags-any"}
	tagFilterAttributes = tagAttributes[1:]
)

func checkStringAttribute(field string, value json.RawMessage) error {
	var text *string
	if json.Unmarshal(value, &text) != nil || text == nil {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", pythonText(value)))
	}
	if utf8.RuneCountInString(*text) > maxResourceNameLength {
		return invalidAttribute(field, fmt.Sprintf("'%s' exceeds maximum length of %d", *text, maxResourceNameLength))
	}
	return nil
}

func checkNameStringAttribute(field string, value json.RawMessage) error {
	if err := checkStringAttribute(field, value); err != nil {
		return err
	}
	if !validResourceName(pythonText(value)) {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", pythonText(value)))
	}
	return nil
}

func checkDescriptionAttribute(_ string, value json.RawMessage) error {
	_, err := parseDescription(value)
	return err
}

func checkBooleanAttribute(_ string, value json.RawMessage) error {
	_, err := parseBooleanAttribute(value)
	return err
}

func checkUUIDAttribute(field string, value json.RawMessage) error {
	var text string
	if !decodeCreateField(value, &text) || !uuids.IsLike(text) {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid UUID", pythonText(value)))
	}
	return nil
}

func checkUUIDOrNoneAttribute(field string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	return checkUUIDAttribute(field, value)
}

func checkIPAddressOrNoneAttribute(field string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	if _, reason := parseIPAddressValue(value); reason != "" {
		return invalidAttribute(field, reason)
	}
	return nil
}
