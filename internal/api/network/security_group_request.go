package network

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

var (
	errInvalidSecurityGroupRequest = errors.New("expected one security_group object with valid fields")
	errSecurityGroupTextLength     = errors.New("security group name and description may contain up to 255 characters")
)

type createSecurityGroupParams struct {
	name        string
	description string
	stateful    bool
	requestOwnership
}

func parseCreateSecurityGroup(data []byte) (createSecurityGroupParams, error) {
	if err := checkRequestAttributes(data, "security_group", securityGroupAttributeSpecs, true); err != nil {
		return createSecurityGroupParams{}, err
	}
	fields, err := readCreateFields(data, "security_group")
	if err != nil {
		return createSecurityGroupParams{}, errInvalidSecurityGroupRequest
	}
	params := createSecurityGroupParams{stateful: true}
	for field, value := range fields {
		var target any
		switch field {
		case "name":
			target = &params.name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return createSecurityGroupParams{}, err
			}
			params.description = *description
			continue
		case "stateful":
			stateful, ok := parseSecurityGroupStateful(value)
			if !ok {
				return createSecurityGroupParams{}, errInvalidSecurityGroupRequest
			}
			params.stateful = stateful
			continue
		case "project_id":
			target = &params.projectID
		case "tenant_id":
			target = &params.tenantID
		default:
			return createSecurityGroupParams{}, errInvalidSecurityGroupRequest
		}
		if !decodeCreateField(value, target) {
			return createSecurityGroupParams{}, errInvalidSecurityGroupRequest
		}
	}
	if !validSecurityGroupName(params.name) {
		return createSecurityGroupParams{}, errSecurityGroupTextLength
	}
	return params, nil
}

func parseUpdateSecurityGroup(data []byte) (app.SecurityGroupUpdate, error) {
	if err := checkRequestAttributes(data, "security_group", securityGroupAttributeSpecs, false); err != nil {
		return app.SecurityGroupUpdate{}, err
	}
	fields, err := readCreateFields(data, "security_group")
	if err != nil {
		return app.SecurityGroupUpdate{}, errInvalidSecurityGroupRequest
	}
	var changes app.SecurityGroupUpdate
	for field, value := range fields {
		var target any
		switch field {
		case "name":
			target = &changes.Name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return app.SecurityGroupUpdate{}, err
			}
			changes.Description = description
			continue
		case "stateful":
			stateful, ok := parseSecurityGroupStateful(value)
			if !ok {
				return app.SecurityGroupUpdate{}, errInvalidSecurityGroupRequest
			}
			changes.Stateful = &stateful
			continue
		default:
			return app.SecurityGroupUpdate{}, errInvalidSecurityGroupRequest
		}
		if !decodeCreateField(value, target) {
			return app.SecurityGroupUpdate{}, errInvalidSecurityGroupRequest
		}
	}
	var name string
	if changes.Name != nil {
		name = *changes.Name
	}
	if !validSecurityGroupName(name) {
		return app.SecurityGroupUpdate{}, errSecurityGroupTextLength
	}
	return changes, nil
}

func parseSecurityGroupStateful(value json.RawMessage) (bool, bool) {
	var text string
	if json.Unmarshal(value, &text) != nil {
		text = string(value)
	}
	stateful, ok := parseBooleanFilters([]string{text})
	if !ok {
		return false, false
	}
	return stateful[0], true
}

func validSecurityGroupName(name string) bool {
	return utf8.RuneCountInString(name) <= maxResourceNameLength
}
