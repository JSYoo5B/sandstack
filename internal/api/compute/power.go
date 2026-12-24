package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func (h handler) changeServerPower(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server action")
	if !ok {
		return
	}
	decoded, err := decodePython(data)
	var actions map[string]json.RawMessage
	if err != nil || len(decoded.keys) != 1 || json.Unmarshal(data, &actions) != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", errMalformedBody.Error())
		return
	}

	if _, ok := actions["trigger_crash_dump"]; ok {
		if !scope.version.atLeast(17) {
			writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
			return
		}
		h.triggerCrashDump(w, r, scope, data)
		return
	}
	if _, ok := actions["os-resetState"]; ok {
		h.resetServerState(w, r, scope, data)
		return
	}
	if _, ok := actions["migrate"]; ok {
		h.migrateServer(w, r, scope, data)
		return
	}
	if _, ok := actions["os-migrateLive"]; ok {
		h.liveMigrateServer(w, r, scope, data)
		return
	}
	if _, ok := actions["evacuate"]; ok {
		h.evacuateServer(w, r, scope, data)
		return
	}
	if _, ok := actions["createBackup"]; ok {
		h.createServerBackup(w, r, scope, data)
		return
	}
	if _, ok := actions["restore"]; ok {
		h.restoreServer(w, r, scope)
		return
	}
	if _, ok := actions["forceDelete"]; ok {
		h.forceDeleteServer(w, r, scope)
		return
	}
	if _, ok := actions["changePassword"]; ok {
		h.changeAdminPassword(w, r, scope, data)
		return
	}
	if _, ok := actions["injectNetworkInfo"]; ok {
		h.injectNetworkInfo(w, r, scope)
		return
	}
	if _, ok := actions["resetNetwork"]; ok {
		writeFault(w, http.StatusGone, "computeFault", removedActionFault)
		return
	}
	if _, ok := actions["os-getConsoleOutput"]; ok {
		h.showConsoleOutput(w, r, scope, data)
		return
	}
	for _, action := range floatingIPActions {
		if _, ok := actions[action]; ok {
			h.changeServerFloatingIP(w, r, scope, action, data)
			return
		}
	}
	for _, action := range fixedIPActions {
		if _, ok := actions[action]; ok {
			h.changeServerFixedIP(w, r, scope, action, data)
			return
		}
	}
	for _, console := range consoleActions {
		if _, ok := actions[console.name]; ok {
			h.getServerConsole(w, r, scope, console.name, console.protocol, console.types, data)
			return
		}
	}
	if _, ok := actions["createImage"]; ok {
		h.createServerImage(w, r, scope, data)
		return
	}
	if _, ok := actions["rebuild"]; ok {
		h.rebuildServer(w, r, scope, data)
		return
	}
	if _, ok := actions["resize"]; ok {
		h.resizeServer(w, r, scope, data)
		return
	}
	if _, ok := actions["confirmResize"]; ok {
		h.finishServerResize(w, r, scope, false)
		return
	}
	if _, ok := actions["revertResize"]; ok {
		h.finishServerResize(w, r, scope, true)
		return
	}

	if _, ok := actions["rescue"]; ok {
		h.rescueServer(w, r, scope, data)
		return
	}
	if _, ok := actions["unrescue"]; ok {
		h.unrescueServer(w, r, scope)
		return
	}

	for _, action := range []string{"shelve", "shelveOffload", "unshelve"} {
		if body, ok := actions[action]; ok {
			h.shelveServer(w, r, scope, action, body)
			return
		}
	}

	for _, action := range []string{"addSecurityGroup", "removeSecurityGroup"} {
		if _, ok := actions[action]; ok {
			h.changeServerSecurityGroup(w, r, scope, action, data)
			return
		}
	}

	var name string
	for candidate := range serverActionRules {
		if actions[candidate] != nil {
			name = candidate
		}
	}
	if name == "" {
		for unknown := range actions {
			writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+unknown)
		}
		return
	}
	var hard bool
	if name == "reboot" {
		body, ok := readActionBody(w, data, rebootSchema())
		if !ok {
			return
		}
		reboot, _ := body.field("reboot")
		rebootType, _ := reboot.field("type")
		hard = strings.EqualFold(rebootType.text, "hard")
	}
	var reason string
	if name == "lock" && scope.version.atLeast(lockedReasonVersion) {
		body, ok := readActionBody(w, data, lockSchema())
		if !ok {
			return
		}
		lock, _ := body.field("lock")
		text, _ := lock.field("locked_reason")
		reason = text.text
	}
	scope, allowed := h.authorizeServer(w, r, scope, serverActionRules[name])
	if !allowed {
		return
	}

	serverID := pathParam(r, "serverID")
	request := scope.actionRequest()
	switch name {
	case "os-start":
		err = h.service.SetPower(request, serverID, true)
	case "os-stop":
		err = h.service.SetPower(request, serverID, false)
	case "reboot":
		err = h.service.Reboot(request, serverID, hard)
	case "pause":
		err = h.service.Pause(request, serverID)
	case "unpause":
		err = h.service.Unpause(request, serverID)
	case "suspend":
		err = h.service.Suspend(request, serverID)
	case "resume":
		err = h.service.Resume(request, serverID)
	case "lock":
		err = h.service.LockWithReason(request, serverID, reason)
	case "unlock":
		if !h.authorizeUnlockOverride(w, r, scope) {
			return
		}
		err = h.service.Unlock(request, serverID)
	}
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound) && (actions["os-start"] != nil || actions["os-stop"] != nil) &&
		!h.service.Mapped(serverID):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Instance "+serverID+" has no mapping to a cell.")
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(serverID, strings.TrimPrefix(decoded.keys[0], "os-")))
	case writeGuestRefusal(w, err):
	case errors.As(err, new(*appcompute.NotReadyError)),
		errors.Is(err, appcompute.ErrForbiddenWithShare):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerPowerState), errors.Is(err, appcompute.ErrServerLocked):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's power state.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}

var serverActionRules = map[string]string{
	"os-start": "os_compute_api:servers:start",
	"os-stop":  "os_compute_api:servers:stop",
	"reboot":   "os_compute_api:servers:reboot",
	"pause":    "os_compute_api:os-pause-server:pause",
	"unpause":  "os_compute_api:os-pause-server:unpause",
	"suspend":  "os_compute_api:os-suspend-server:suspend",
	"resume":   "os_compute_api:os-suspend-server:resume",
	"lock":     "os_compute_api:os-lock-server:lock",
	"unlock":   "os_compute_api:os-lock-server:unlock",
}

func (h handler) authorizeUnlockOverride(w http.ResponseWriter, r *http.Request, scope requestScope) bool {
	owner, found := h.service.Owner(pathParam(r, "serverID"))
	if !found || owner.ProjectID != scope.projectID {
		return true
	}
	expected := appcompute.LockedByAdmin
	if scope.actorProjectID == "" {
		expected = appcompute.LockedByOwner
	}
	if owner.LockedBy == "" || owner.LockedBy == expected {
		return true
	}
	return h.authorize(w, scope, "os_compute_api:os-lock-server:unlock:unlock_override",
		policy.Target{"project_id": owner.ProjectID})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L526-L543
func rebootSchema() schema {
	var types []pyValue
	for _, name := range []string{"HARD", "Hard", "hard", "SOFT", "Soft", "soft"} {
		types = append(types, pyValue{kind: pyString, text: name})
	}
	return envelopeSchema("reboot", schema{
		typeRule("object"),
		propertiesRule(property{"type", schema{typeRule("string"), enumRule(types...)}}),
		requiredRule("type"),
		closedRule("type"),
	})
}
