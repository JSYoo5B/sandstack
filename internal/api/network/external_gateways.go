package network

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

var errMalformedGateways = errors.New("malformed external gateway action body")

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_extra_gws_db.py#L493-L628
func parseExternalGateways(
	items []map[string]json.RawMessage, action app.ExternalGatewayAction,
) ([]app.RouterGatewayUpdate, error) {
	gateways := make([]app.RouterGatewayUpdate, len(items))
	for i, item := range items {
		value, found := item["network_id"]
		switch {
		case found:
		case action == app.RemoveExternalGateways:
			gateways[i].NetworkMissing = true
		case action != app.AddExternalGateways || item == nil || len(item) > 0:
			return nil, errMalformedGateways
		}
		if found && !falsyJSON(value) {
			gateways[i].NetworkID = pythonText(value)
		}
		if value, found := item["external_fixed_ips"]; found {
			fixedIPs, err := parseExternalFixedIPs(value)
			if err != nil {
				return nil, errMalformedGateways
			}
			gateways[i].ExternalFixedIPs = fixedIPs
		}
		if value, found := item[qosPolicyIDField]; found {
			gateways[i].QoS = &app.QoSAttachment{}
			if !falsyJSON(value) {
				gateways[i].QoS.PolicyID = strings.ToLower(pythonText(value))
			}
		}
		if value, found := item["enable_snat"]; found {
			var enabled *bool
			if json.Unmarshal(value, &enabled) != nil || enabled == nil {
				return nil, errMalformedGateways
			}
			gateways[i].EnableSNAT = enabled
		}
	}
	return gateways, nil
}

// externalGatewayAttributes names the keys of the gateways twice, because
// Neutron checks the attribute both as a list of its definition and as a list.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L224-L252
func externalGatewayAttributes(requested json.RawMessage, items []map[string]json.RawMessage) []app.PolicyAttribute {
	attribute := app.PolicyAttribute{Name: "external_gateways", ItemKeys: portPolicyListKeys(requested)}
	if !isNull(requested) {
		sent := map[string]json.RawMessage{}
		for _, item := range items {
			maps.Copy(sent, item)
		}
		attribute.Keys = gatewayPolicyKeys(sent, "network_id", "external_fixed_ips", "enable_snat")
	}
	return []app.PolicyAttribute{attribute}
}

func (h handler) changeExternalGateways(name string, action app.ExternalGatewayAction) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "router")
		if !ok {
			return
		}
		w, ifMatch, ok := constrainRevision(w, r)
		if !ok {
			return
		}
		var items []map[string]json.RawMessage
		var requested json.RawMessage
		envelope, envelopeErr := readObject(data)
		var fields map[string]json.RawMessage
		if envelopeErr == nil {
			fields, envelopeErr = readObject(envelope["router"])
		}
		malformed := envelopeErr != nil
		if !malformed {
			var found bool
			if requested, found = fields["external_gateways"]; found {
				malformed = !falsyJSON(requested) && json.Unmarshal(requested, &items) != nil
			}
		}

		routerID := pathParam(r, "routerID")
		caller := h.policyCaller(r)
		target, found := h.service.RouterTarget(routerID)
		acting := caller.acting(projectID, target, found)
		if _, err := h.service.GetRouter(acting, routerID); err != nil {
			writeRouterError(w, routerID, err)
			return
		}
		var attributes []app.PolicyAttribute
		if requested != nil {
			attributes = externalGatewayAttributes(requested, items)
		}
		if !caller.authorizeShow(w, "get_router", target) ||
			!caller.authorizeCreate(w, name, attributes, target) {
			return
		}
		gateways, err := parseExternalGateways(items, action)
		if malformed || err != nil {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		for i := range gateways {
			gateways[i].AllNetworks = caller.global
			if gateways[i].QoS != nil {
				caller.bindGateway(projectID, &gateways[i])
			}
		}
		router, err := h.service.ChangeExternalGateways(acting, routerID, action, gateways, ifMatch)
		if errors.Is(err, app.ErrGatewayNetworkMissing) {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		if err != nil {
			writeRouterError(w, routerID, err)
			return
		}
		writeJSON(w, http.StatusOK, h.describeActedRouter(router, h.policyCaller(r)))
	}
}
