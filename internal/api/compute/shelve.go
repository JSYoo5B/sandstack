package compute

import (
	"encoding/json"
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	unshelveZoneVersion = 77
	unshelveHostVersion = 91
	unshelveToHostRule  = "os_compute_api:os-shelve:unshelve_to_host"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L93-L111
var unshelveV291Schema = schema{
	typeRule("object", "null"),
	propertiesRule(
		property{"availability_zone", schema{typeRule("string", "null")}},
		property{"host", schema{typeRule("string")}},
	),
	closedRule("availability_zone", "host"),
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L49-L66
var unshelveV277Schema = schema{
	typeRule("object", "null"),
	propertiesRule(property{"availability_zone", schema{
		typeRule("string"), nameFormatRule(), minLengthRule(1), maxLengthRule(255),
	}}),
	requiredRule("availability_zone"),
	closedRule("availability_zone"),
}

func parseUnshelve(raw json.RawMessage, version microversion) (appcompute.ServerUnshelve, error) {
	var destination appcompute.ServerUnshelve
	if !version.atLeast(unshelveZoneVersion) {
		return destination, nil
	}
	value, err := decodePython(raw)
	if err != nil {
		return destination, err
	}
	rules := unshelveV277Schema
	if version.atLeast(unshelveHostVersion) {
		rules = unshelveV291Schema
	}
	if err := rules.check(value, []string{"unshelve"}); err != nil {
		return destination, err
	}
	if value.kind != pyDict {
		return destination, nil
	}
	if zone, ok := value.field("availability_zone"); ok {
		destination.SetZone, destination.Zone = true, zone.text
		destination.EmptyZone = zone.kind == pyString && zone.text == ""
	}
	if host, ok := value.field("host"); ok {
		destination.Host = host.text
	}
	return destination, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/shelve.py#L92-L153
func (h handler) shelveServer(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string, body json.RawMessage,
) {
	var destination appcompute.ServerUnshelve
	if action == "unshelve" {
		var err error
		if destination, err = parseUnshelve(body, scope.version); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
	}
	rules := map[string]string{
		"shelve":        "os_compute_api:os-shelve:shelve",
		"shelveOffload": "os_compute_api:os-shelve:shelve_offload",
		"unshelve":      "os_compute_api:os-shelve:unshelve",
	}
	scope, allowed := h.authorizeServer(w, r, scope, rules[action])
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	var err error
	switch action {
	case "shelve":
		err = h.servers.Shelve(scope.actionRequest(), serverID)
	case "shelveOffload":
		err = h.servers.ShelveOffload(scope.actionRequest(), serverID)
	case "unshelve":
		owner, _ := h.service.Owner(serverID)
		target := policy.Target{"project_id": owner.ProjectID, "user_id": owner.UserID}
		destination.AuthorizeHost = func() bool {
			return h.policy.Authorize(unshelveToHostRule, scope.credentials, target) == nil
		}
		err = h.servers.UnshelveTo(scope.actionRequest(), serverID, destination)
	}

	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var zoneErr *appcompute.CreateError
	var hostZoneErr *appcompute.UnshelveHostZoneError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrUnshelveHostForbidden):
		writeFault(w, http.StatusForbidden, "forbidden",
			"Policy doesn't allow "+unshelveToHostRule+" to be performed.")
	case writeGuestRefusal(w, err):
	case errors.Is(err, appcompute.ErrForbiddenWithShare):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(pathParam(r, "serverID"), action))
	case errors.As(err, &lockedErr), errors.As(err, &stateErr), errors.As(err, &hostZoneErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &zoneErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case writeImageCreateFault(w, err):
	case writeImageFieldFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's shelved state.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}
