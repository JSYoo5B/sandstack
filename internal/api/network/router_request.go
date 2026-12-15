package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var errInvalidRouterRequest = errors.New("expected one router object with valid fields")

type createRouterParams struct {
	name                  string
	description           string
	adminStateUp          bool
	gateway               app.RouterGatewayUpdate
	availabilityZoneHints []string
	requestOwnership
}

func parseCreateRouter(data []byte) (createRouterParams, error) {
	params := createRouterParams{adminStateUp: true}
	fields := app.RouterUpdate{
		Name: &params.name, Description: &params.description, AdminStateUp: &params.adminStateUp,
	}
	err := parseRouterFields(data, &fields, &params)
	if fields.Gateway != nil {
		params.gateway = *fields.Gateway
	}
	return params, err
}

var errInvalidRouterGateway = errors.New("external_gateway_info requires a network_id UUID")

type routerGatewayFieldError struct{ reason string }

func (e routerGatewayFieldError) Error() string {
	return "Invalid input for external_gateway_info. Reason: " + e.reason + "."
}

func parseRouterGateway(data json.RawMessage) (*app.RouterGatewayUpdate, error) {
	if bytes.Equal(data, []byte("null")) {
		return &app.RouterGatewayUpdate{}, nil
	}
	fields, err := readUniqueObject(data)
	if err != nil {
		return nil, errInvalidRouterGateway
	}
	if len(fields) == 0 {
		return &app.RouterGatewayUpdate{}, nil
	}
	for field := range fields {
		if field != "network_id" && field != "enable_snat" && field != "external_fixed_ips" {
			return nil, errInvalidRouterGateway
		}
	}
	var networkID string
	if !decodeCreateField(fields["network_id"], &networkID) || !resourceUUIDPattern.MatchString(networkID) {
		return nil, errInvalidRouterGateway
	}
	update := &app.RouterGatewayUpdate{NetworkID: strings.ToLower(networkID)}
	if value, ok := fields["external_fixed_ips"]; ok {
		if update.ExternalFixedIPs, err = parseExternalFixedIPs(value); err != nil {
			return nil, err
		}
	}
	if value, ok := fields["enable_snat"]; ok {
		if update.EnableSNAT, err = parseEnableSNAT(value); err != nil {
			return nil, err
		}
	}
	return update, nil
}

func parseExternalFixedIPs(value json.RawMessage) ([]app.RouterGatewayFixedIP, error) {
	invalidFormat := func(raw json.RawMessage) error {
		return routerGatewayFieldError{reason: fmt.Sprintf("Invalid data format for fixed IP: '%s'", pythonText(raw))}
	}
	var entries []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &entries) != nil {
		return nil, invalidFormat(value)
	}
	fixedIPs := make([]app.RouterGatewayFixedIP, 0, len(entries))
	var seen []string
	for _, entry := range entries {
		fields, err := readUniqueObject(entry)
		if err != nil {
			return nil, invalidFormat(entry)
		}
		var fixedIP app.RouterGatewayFixedIP
		if raw, ok := fields["ip_address"]; ok {
			text := pythonText(raw)
			if slices.Contains(seen, text) {
				return nil, routerGatewayFieldError{reason: fmt.Sprintf("Duplicate IP address '%s'", text)}
			}
			address, reason := parseIPAddressValue(raw)
			if reason != "" {
				return nil, routerGatewayFieldError{reason: reason}
			}
			seen = append(seen, text)
			fixedIP.Address = address
		}
		if raw, ok := fields["subnet_id"]; ok {
			if !decodeCreateField(raw, &fixedIP.SubnetID) || !resourceUUIDPattern.MatchString(fixedIP.SubnetID) {
				return nil, routerGatewayFieldError{reason: fmt.Sprintf("'%s' is not a valid UUID", pythonText(raw))}
			}
			fixedIP.SubnetID = strings.ToLower(fixedIP.SubnetID)
		}
		fixedIPs = append(fixedIPs, fixedIP)
	}
	return fixedIPs, nil
}

func parseEnableSNAT(value json.RawMessage) (*bool, error) {
	var enabled bool
	if json.Unmarshal(value, &enabled) == nil {
		return &enabled, nil
	}
	var text string
	if json.Unmarshal(value, &text) != nil {
		var number json.Number
		if json.Unmarshal(value, &number) != nil {
			return nil, booleanFilterError{value: pythonText(value)}
		}
		text = number.String()
	}
	states, err := parseNativeBooleanFilters([]string{text})
	if err != nil {
		return nil, err
	}
	return &states[0], nil
}

func parseRouterFields(data []byte, changes *app.RouterUpdate, create *createRouterParams) error {
	fields, err := readCreateFields(data, "router")
	if err != nil {
		return errInvalidRouterRequest
	}
	var ownership *requestOwnership
	if create != nil {
		ownership = &create.requestOwnership
	}
	for field, value := range fields {
		var target any
		switch field {
		case "name":
			target = &changes.Name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return err
			}
			changes.Description = description
			if create != nil {
				create.description = *description
			}
			continue
		case "admin_state_up":
			target = &changes.AdminStateUp
		case "external_gateway_info":
			changes.Gateway, err = parseRouterGateway(value)
			if err != nil {
				return err
			}
			continue
		case "routes":
			if ownership != nil {
				return errInvalidRouterRequest
			}
			changes.Routes, err = parseRouterRoutes(value)
			if err != nil {
				return err
			}
			continue
		case availabilityZoneHintsField:
			if create == nil {
				return errReadOnlyAvailabilityZoneHints
			}
			create.availabilityZoneHints, err = parseAvailabilityZoneHints(value)
			if err != nil {
				return err
			}
			continue
		case "project_id":
			if ownership == nil {
				return errInvalidRouterRequest
			}
			target = &ownership.projectID
		case "tenant_id":
			if ownership == nil {
				return errInvalidRouterRequest
			}
			target = &ownership.tenantID
		default:
			return errInvalidRouterRequest
		}
		if !decodeCreateField(value, target) {
			return errInvalidRouterRequest
		}
	}
	if changes.Name != nil && !validResourceName(*changes.Name) {
		return errors.New("router name must be printable and contain at most 255 characters")
	}
	return nil
}

var errInvalidRouterRouteRequest = errors.New("routes must be an array of IPv4 destination CIDRs and next-hop addresses")

func parseRouterRouteAction(data []byte) ([]domain.RouterRoute, error) {
	fields, err := readCreateFields(data, "router")
	if err != nil || len(fields) != 1 || bytes.Equal(fields["routes"], []byte("null")) {
		return nil, errInvalidRouterRouteRequest
	}
	return parseRouterRoutes(fields["routes"])
}

func parseRouterRoutes(data json.RawMessage) ([]domain.RouterRoute, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, errInvalidRouterRouteRequest
	}
	// Neutron normalizes a null route list to an explicit empty replacement.
	routes := make([]domain.RouterRoute, 0, len(entries))
	for _, entry := range entries {
		fields, err := readUniqueObject(entry)
		var destination, nextHop string
		if err != nil || len(fields) != 2 || !decodeCreateField(fields["destination"], &destination) ||
			!decodeCreateField(fields["nexthop"], &nextHop) {
			return nil, errInvalidRouterRouteRequest
		}
		prefix, err := netip.ParsePrefix(destination)
		if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || prefix.Addr().IsLoopback() {
			return nil, errInvalidRouterRouteRequest
		}
		address, err := netip.ParseAddr(nextHop)
		if err != nil || !address.Is4() {
			return nil, errInvalidRouterRouteRequest
		}
		routes = append(routes, domain.RouterRoute{Destination: prefix, NextHop: address})
	}
	return routes, nil
}
