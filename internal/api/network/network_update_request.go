package network

import app "github.com/JSYoo5B/sandstack/internal/app/network"

func parseUpdateNetwork(data []byte) (app.NetworkUpdate, []app.PolicyAttribute, error) {
	changes, err := parseUpdateNetworkFields(data)
	if err != nil {
		return app.NetworkUpdate{}, nil, err
	}
	fields, _ := readCreateFields(data, "network")
	var attributes []app.PolicyAttribute
	changes.Provider, attributes, err = parseProviderRequest(fields)
	if err != nil {
		return app.NetworkUpdate{}, nil, err
	}
	changes.External, err = parseExternal(fields)
	if err != nil {
		return app.NetworkUpdate{}, nil, err
	}
	if changes.External != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: externalField})
	}
	changes.IsDefault, err = parseIsDefault(fields)
	if err != nil {
		return app.NetworkUpdate{}, nil, err
	}
	if changes.IsDefault != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: isDefaultField})
	}
	if changes.MTU != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: mtuField})
	}
	id, err := parseQoSPolicyID(fields)
	if err != nil {
		return app.NetworkUpdate{}, nil, err
	}
	if id != nil {
		changes.QoS = &app.QoSAttachment{PolicyID: *id}
		attributes = append(attributes, app.PolicyAttribute{Name: qosPolicyIDField})
	}
	return changes, attributes, nil
}

func parseUpdateNetworkFields(data []byte) (app.NetworkUpdate, error) {
	fields, err := readCreateFields(data, "network")
	if err != nil {
		return app.NetworkUpdate{}, errInvalidCreateRequest
	}
	var changes app.NetworkUpdate
	for field, value := range fields {
		var target any
		switch field {
		case "name":
			target = &changes.Name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return app.NetworkUpdate{}, err
			}
			changes.Description = description
			continue
		case "admin_state_up", "port_security_enabled", "shared":
			enabled, err := parseBooleanAttribute(value)
			if err != nil {
				return app.NetworkUpdate{}, err
			}
			switch field {
			case "admin_state_up":
				changes.AdminStateUp = enabled
			case "shared":
				changes.Shared = enabled
			default:
				changes.PortSecurityEnabled = enabled
			}
			continue
		case availabilityZoneHintsField:
			return app.NetworkUpdate{}, errReadOnlyAvailabilityZoneHints
		case mtuField:
			mtu, err := parseMTU(value)
			if err != nil {
				return app.NetworkUpdate{}, err
			}
			changes.MTU = &mtu
			continue
		case providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField, segmentsField,
			externalField, isDefaultField, qosPolicyIDField, dnsDomainField:
			continue
		default:
			return app.NetworkUpdate{}, errInvalidCreateRequest
		}
		if !decodeCreateField(value, target) {
			return app.NetworkUpdate{}, errInvalidCreateRequest
		}
	}
	if changes.Name != nil && !validResourceName(*changes.Name) {
		return app.NetworkUpdate{}, errInvalidNetworkName
	}
	return changes, nil
}
