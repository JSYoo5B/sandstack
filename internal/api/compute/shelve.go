package compute

import (
	"encoding/json"
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const unshelveZoneVersion = 77

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L49-L66
var unshelveV277Schema = schema{
	typeRule("object", "null"),
	propertiesRule(property{"availability_zone", schema{
		typeRule("string"), nameFormatRule(), minLengthRule(1), maxLengthRule(255),
	}}),
	requiredRule("availability_zone"),
	closedRule("availability_zone"),
}

func parseUnshelveZone(raw json.RawMessage, version microversion) (*string, error) {
	if !version.atLeast(unshelveZoneVersion) {
		return nil, nil
	}
	value, err := decodePython(raw)
	if err != nil {
		return nil, err
	}
	if err := unshelveV277Schema.check(value, []string{"unshelve"}); err != nil {
		return nil, err
	}
	if value.kind != pyDict {
		return nil, nil
	}
	zone := value.fields["availability_zone"].text
	return &zone, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/shelve.py#L92-L153
func (h handler) shelveServer(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string, body json.RawMessage,
) {
	var zone *string
	if action == "unshelve" {
		var err error
		if zone, err = parseUnshelveZone(body, scope.version); err != nil {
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
		err = h.service.ShelveOffload(scope.actionRequest(), serverID)
	case "unshelve":
		if zone != nil {
			err = h.servers.UnshelveToZone(scope.actionRequest(), serverID, *zone)
		} else {
			err = h.servers.Unshelve(scope.actionRequest(), serverID)
		}
	}

	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var zoneErr *appcompute.CreateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &zoneErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's shelved state.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}
