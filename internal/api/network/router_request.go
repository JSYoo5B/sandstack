package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var errInvalidRouterRequest = errors.New("expected one router object with valid fields")

type createRouterParams struct {
	name                  string
	description           string
	adminStateUp          bool
	gateway               app.RouterGatewayUpdate
	availabilityZoneHints []string
	options               app.RouterOptions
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

type routerGatewayFieldError struct{ reason string }

func (e routerGatewayFieldError) Error() string {
	return "Invalid input for external_gateway_info. Reason: " + e.reason + "."
}

func parseRouterGateway(data json.RawMessage) (*app.RouterGatewayUpdate, error) {
	if falsyJSON(data) {
		return &app.RouterGatewayUpdate{}, nil
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, routerGatewayFieldError{reason: "'" + pythonText(data) + "' is not a dictionary"}
	}
	fields, err := readObject(data)
	if err != nil {
		return nil, errInvalidRouterRequest
	}
	provided := slices.Sorted(maps.Keys(fields))
	if _, ok := fields["network_id"]; !ok {
		return nil, routerGatewayFieldError{reason: "Validation of dictionary's keys failed. " +
			"Expected keys: {'network_id'} Provided keys: " + pythonKeySet(provided)}
	}
	unexpected := slices.DeleteFunc(provided, func(field string) bool {
		return field == "network_id" || field == "enable_snat" || field == "external_fixed_ips" || field == qosPolicyIDField
	})
	if len(unexpected) > 0 {
		return nil, routerGatewayFieldError{reason: "Unexpected keys supplied: " + strings.Join(unexpected, ", ")}
	}
	var networkID string
	if !decodeCreateField(fields["network_id"], &networkID) || !uuids.IsLike(networkID) {
		return nil, routerGatewayFieldError{reason: "'" + pythonText(fields["network_id"]) + "' is not a valid UUID"}
	}
	update := &app.RouterGatewayUpdate{NetworkID: strings.ToLower(networkID)}
	if value, ok := fields[qosPolicyIDField]; ok {
		id := ""
		if string(value) != "null" && (!decodeCreateField(value, &id) || !uuids.IsLike(id)) {
			return nil, routerGatewayFieldError{reason: "'" + pythonText(value) + "' is not a valid UUID"}
		}
		update.QoS = &app.QoSAttachment{PolicyID: strings.ToLower(id)}
	}
	if value, ok := fields["external_fixed_ips"]; ok {
		if update.ExternalFixedIPs, err = parseExternalFixedIPs(value); err != nil {
			return nil, err
		}
	}
	if value, ok := fields["enable_snat"]; ok {
		if update.EnableSNAT, err = parseBooleanAttribute(value); err != nil {
			return nil, err
		}
	}
	return update, nil
}

func falsyJSON(data json.RawMessage) bool {
	var value any
	if json.Unmarshal(data, &value) != nil {
		return false
	}
	switch typed := value.(type) {
	case nil:
		return true
	case bool:
		return !typed
	case float64:
		return typed == 0
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

func parseExternalFixedIPs(value json.RawMessage) ([]app.FixedIPRequest, error) {
	return parseFixedIPRequests(value, func(reason string) error { return routerGatewayFieldError{reason: reason} })
}

func parseBooleanAttribute(value json.RawMessage) (*bool, error) {
	if bytes.Equal(value, []byte("null")) {
		return nil, booleanFilterError{value: pythonText(value)}
	}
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
	if err := checkRequestAttributes(data, "router", routerAttributeSpecs, create != nil); err != nil {
		return err
	}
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
			enabled, err := parseBooleanAttribute(value)
			if err != nil {
				return err
			}
			if create != nil {
				create.adminStateUp = *enabled
			}
			changes.AdminStateUp = enabled
			continue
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
			changes.Routes, err = parseRouterRoutes(value, true)
			if err != nil {
				return err
			}
			continue
		case availabilityZoneHintsField:
			hints, err := parseAvailabilityZoneHints(value)
			if err != nil {
				return err
			}
			if create != nil {
				create.availabilityZoneHints = hints
			}
			changes.AvailabilityZoneHints = &hints
			continue
		case "enable_default_route_bfd", "enable_default_route_ecmp":
			var enabled *bool
			if !isNull(value) {
				var err error
				if enabled, err = parseBooleanAttribute(value); err != nil {
					return err
				}
			}
			switch {
			case create == nil && field == "enable_default_route_bfd":
				changes.DefaultRouteBFD = enabled
			case create == nil:
				changes.DefaultRouteECMP = enabled
			case field == "enable_default_route_bfd":
				create.options.DefaultRouteBFD = enabled
			default:
				create.options.DefaultRouteECMP = enabled
			}
			continue
		case "ha":
			var enabled *bool
			if !isNull(value) {
				var err error
				if enabled, err = parseBooleanAttribute(value); err != nil {
					return err
				}
			}
			if create == nil {
				changes.HA = enabled
			} else {
				create.options.HA = enabled
			}
			continue
		case "flavor_id":
			if create == nil {
				return errInvalidRouterRequest
			}
			flavorID := pythonText(value)
			create.options.FlavorID = &flavorID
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

type routerRouteFieldError struct{ reason string }

func (e routerRouteFieldError) Error() string {
	return "Invalid input for routes. Reason: " + e.reason + "."
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/extraroute_db.py#L140-L253
func parseRouterRouteAction(body map[string]json.RawMessage, add bool) ([]domain.RouterRoute, bool) {
	router, err := readObject(body["router"])
	if err != nil {
		return nil, false
	}
	raw, found := router["routes"]
	if !found || isNull(raw) {
		return nil, false
	}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		empty := string(bytes.TrimSpace(raw))
		return nil, !add && (empty == "{}" || empty == `""`)
	}
	routes := make([]domain.RouterRoute, 0, len(entries))
	for _, entry := range entries {
		fields, err := readObject(entry)
		if err != nil {
			return nil, false
		}
		destination, hasDestination := fields["destination"]
		nextHop, hasNextHop := fields["nexthop"]
		if !hasDestination || !hasNextHop || isContainer(destination) || isContainer(nextHop) {
			return nil, false
		}
		pair, err := json.Marshal(map[string]json.RawMessage{"destination": destination, "nexthop": nextHop})
		if err != nil {
			return nil, false
		}
		route, err := parseRouterRoute(pair)
		switch {
		case err == nil:
			routes = append(routes, route)
		case add:
			return nil, false
		}
	}
	return routes, true
}

func isContainer(value json.RawMessage) bool {
	trimmed := bytes.TrimSpace(value)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

func parseRouterRoutes(data json.RawMessage, unique bool) ([]domain.RouterRoute, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, routerRouteFieldError{reason: "Invalid data format for hostroute: '" + pythonText(data) + "'"}
	}
	// Neutron normalizes a null route list to an explicit empty replacement.
	routes := make([]domain.RouterRoute, 0, len(entries))
	seen := make(map[domain.RouterRoute]bool, len(entries))
	for _, entry := range entries {
		route, err := parseRouterRoute(entry)
		if err != nil {
			return nil, err
		}
		if unique && seen[route] {
			return nil, routerRouteFieldError{reason: "Duplicate hostroute '" + pythonText(entry) + "'"}
		}
		seen[route] = true
		routes = append(routes, route)
	}
	return routes, nil
}

func parseRouterRoute(entry json.RawMessage) (domain.RouterRoute, error) {
	fields, err := readObject(entry)
	if err != nil {
		return domain.RouterRoute{}, routerRouteFieldError{reason: "Invalid input. '" + pythonText(entry) +
			"' must be a dictionary with keys: ['destination', 'nexthop']"}
	}
	_, hasDestination := fields["destination"]
	_, hasNextHop := fields["nexthop"]
	if len(fields) != 2 || !hasDestination || !hasNextHop {
		return domain.RouterRoute{}, routerRouteFieldError{reason: "Validation of dictionary's keys failed. " +
			"Expected keys: {'destination', 'nexthop'} Provided keys: " +
			pythonKeySet(slices.Sorted(maps.Keys(fields)))}
	}
	var destination, nextHop string
	invalidDestination := routerRouteFieldError{reason: "'" + pythonText(fields["destination"]) + "' is not a valid CIDR"}
	if !decodeCreateField(fields["destination"], &destination) {
		return domain.RouterRoute{}, invalidDestination
	}
	prefix, err := netip.ParsePrefix(destination)
	if err != nil || prefix != prefix.Masked() {
		return domain.RouterRoute{}, invalidDestination
	}
	if prefix.Addr().IsLoopback() {
		return domain.RouterRoute{}, routerRouteFieldError{reason: "'" + destination + "' is not a routable CIDR"}
	}
	invalidNextHop := routerRouteFieldError{reason: "'" + pythonText(fields["nexthop"]) + "' is not a valid IP address"}
	if !decodeCreateField(fields["nexthop"], &nextHop) {
		return domain.RouterRoute{}, invalidNextHop
	}
	address, err := netip.ParseAddr(nextHop)
	if err != nil || address.Zone() != "" {
		return domain.RouterRoute{}, invalidNextHop
	}
	return domain.RouterRoute{Destination: prefix, NextHop: address}, nil
}

func pythonKeySet(keys []string) string {
	if len(keys) == 0 {
		return "set()"
	}
	return "{'" + strings.Join(keys, "', '") + "'}"
}
