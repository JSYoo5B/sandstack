package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const (
	fixedIPActionRemovedVersion = 44
	multinicRulePrefix          = "os_compute_api:os-multinic:"
)

var fixedIPActions = []string{"addFixedIp", "removeFixedIp"}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/multinic.py
var (
	addFixedIPSchema = envelopeSchema("addFixedIp", schema{
		typeRule("object"),
		propertiesRule(property{"networkId", schema{typeRule("string", "number"), minLengthRule(1), maxLengthRule(36)}}),
		requiredRule("networkId"),
		closedRule("networkId"),
	})
	removeFixedIPSchema = envelopeSchema("removeFixedIp", schema{
		typeRule("object"),
		propertiesRule(property{"address", schema{typeRule("string"), ipAddressRule()}}),
		requiredRule("address"),
		closedRule("address"),
	})
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/multinic.py
func (h handler) changeServerFixedIP(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string, data []byte,
) {
	if scope.version.atLeast(fixedIPActionRemovedVersion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
		return
	}
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	rules, rule := addFixedIPSchema, multinicRulePrefix+"add"
	if action == "removeFixedIp" {
		rules, rule = removeFixedIPSchema, multinicRulePrefix+"remove"
	}
	if !validateNovaBody(w, body, rules) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	fields := body.fields[action].fields
	if action == "addFixedIp" {
		err = h.servers.AddFixedIP(scope.actionRequest(), serverID, fields["networkId"].text)
	} else {
		err = h.servers.RemoveFixedIP(scope.actionRequest(), serverID, fields["address"].text)
	}
	var locked *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &locked):
		writeUnexpectedFault(w, "nova.exception.InstanceIsLocked")
	case err != nil:
		writeUnexpectedFault(w, "Exception")
	default:
		writeEmpty(w, http.StatusAccepted)
	}
}
