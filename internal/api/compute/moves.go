package compute

import (
	"errors"
	"net/http"
	"slices"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	forceCompleteMicroversion   = 22
	abortMigrationMicroversion  = 24
	liveBlockAutoMicroversion   = 25
	evacuateHostForceVersion    = 29
	liveForceMicroversion       = 30
	liveAsyncMicroversion       = 34
	migrateHostMicroversion     = 56
	forceRemovedMicroversion    = 68
	evacuateSharedStorageOption = 14
)

var truthyWords = []string{"True", "TRUE", "true", "1", "ON", "On", "on", "YES", "Yes", "yes"}

func booleanSchema(extra ...string) schema {
	choices := []pyValue{{kind: pyBool, flag: true}}
	for _, word := range truthyWords {
		choices = append(choices, pyValue{kind: pyString, text: word})
	}
	choices = append(choices, pyValue{kind: pyBool})
	for _, word := range append([]string{
		"False", "FALSE", "false", "0", "OFF", "Off", "off", "NO", "No", "no",
	}, extra...) {
		choices = append(choices, pyValue{kind: pyString, text: word})
	}
	return schema{typeRule("boolean", "string"), enumRule(choices...)}
}

func truthy(value pyValue) bool {
	return value.flag || slices.Contains(truthyWords, value.text)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/migrate_server.py#L17-L89
func coldMigrateSchema() schema {
	return envelopeSchema("migrate", schema{
		typeRule("object", "null"),
		propertiesRule(property{"host", schema{
			typeRule("string", "null"), fqdnParameter[1], fqdnParameter[2], fqdnParameter[3],
		}}),
		closedRule("host"),
	})
}

func liveMigrateSchema(version microversion) schema {
	host := property{"host", schema{typeRule("string", "null"), fqdnParameter[1], fqdnParameter[2], fqdnParameter[3]}}
	properties := []property{{"block_migration", booleanSchema()}, host}
	required := []string{"block_migration", "host"}
	switch {
	case !version.atLeast(liveBlockAutoMicroversion):
		properties = []property{properties[0], {"disk_over_commit", booleanSchema()}, host}
		required = []string{"block_migration", "disk_over_commit", "host"}
	default:
		properties[0].schema = booleanSchema("auto")
		if version.atLeast(liveForceMicroversion) && !version.atLeast(forceRemovedMicroversion) {
			properties = append(properties, property{"force", booleanSchema()})
		}
	}
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	return envelopeSchema("os-migrateLive", schema{
		typeRule("object"), propertiesRule(properties...), requiredRule(required...), closedRule(names...),
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/evacuate.py#L19-L55
func evacuateSchema(version microversion) schema {
	properties := []property{{"host", fqdnParameter}}
	var required []string
	if !version.atLeast(evacuateSharedStorageOption) {
		properties = append(properties, property{"onSharedStorage", booleanSchema()})
		required = []string{"onSharedStorage"}
	}
	properties = append(properties, property{"adminPass", schema{typeRule("string")}})
	if version.atLeast(evacuateHostForceVersion) && !version.atLeast(forceRemovedMicroversion) {
		properties = append(properties, property{"force", booleanSchema()})
	}
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	return envelopeSchema("evacuate", schema{
		typeRule("object"), propertiesRule(properties...), requiredRule(required...), closedRule(names...),
	})
}

func readActionBody(w http.ResponseWriter, data []byte, rules schema) (pyValue, bool) {
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return pyValue{}, false
	}
	return body, validateNovaBody(w, body, rules)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrate_server.py#L38-L86
func (h handler) migrateServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	rules := schema{}
	if scope.version.atLeast(migrateHostMicroversion) {
		rules = coldMigrateSchema()
	}
	body, ok := readActionBody(w, data, rules)
	if !ok {
		return
	}
	var host string
	if scope.version.atLeast(migrateHostMicroversion) {
		host = body.fields["migrate"].fields["host"].text
	}
	rule := "os_compute_api:os-migrate-server:migrate"
	if host != "" {
		rule += ":host"
	}
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	writeMoveResult(w, r, "migrate", h.servers.ColdMigrate(scope.actionRequest(), serverID, host))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrate_server.py#L88-L175
func (h handler) liveMigrateServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, liveMigrateSchema(scope.version))
	if !ok {
		return
	}
	fields := body.fields["os-migrateLive"].fields
	spec := appcompute.LiveMigration{Host: fields["host"].text, Async: scope.version.atLeast(34)}
	rule := "os_compute_api:os-migrate-server:migrate_live"
	if spec.Host != "" {
		rule += ":host"
	}
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return
	}
	force := truthy(fields["force"])
	if force && spec.Host == "" {
		writeFault(w, http.StatusBadRequest, "badRequest", "Can't force to a non-provided destination")
		return
	}
	spec.Forced = spec.Host != "" && (force || !scope.version.atLeast(liveForceMicroversion))
	failure, err := h.servers.LiveMigrate(scope.actionRequest(), pathParam(r, "serverID"), spec)
	var stopped *appcompute.GuestNotRunningError
	if errors.As(failure, &stopped) && !scope.version.atLeast(liveAsyncMicroversion) {
		writeFault(w, http.StatusConflict, "conflictingRequest", "Cannot 'os-migrateLive' instance "+
			stopped.ServerID+" while it is in power_state "+stopped.State)
		return
	}
	if err == nil && failure != nil && !scope.version.atLeast(liveAsyncMicroversion) {
		writeFault(w, http.StatusBadRequest, "badRequest", failure.Error())
		return
	}
	writeMoveResult(w, r, "os-migrateLive", err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/evacuate.py#L87-L183
func (h handler) evacuateServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, evacuateSchema(scope.version))
	if !ok {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-evacuate")
	if !allowed {
		return
	}
	fields := body.fields["evacuate"].fields
	var host *string
	if value, ok := fields["host"]; ok {
		host = &value.text
	}
	if truthy(fields["force"]) && (host == nil || *host == "") {
		writeFault(w, http.StatusBadRequest, "badRequest", "Can't force to a non-provided destination")
		return
	}
	shared := truthy(fields["onSharedStorage"])
	password, hasPassword := fields["adminPass"]
	if shared && hasPassword {
		writeFault(w, http.StatusBadRequest, "badRequest", "admin password can't be changed on existing disk")
		return
	}
	serverID := pathParam(r, "serverID")
	known, same, err := h.service.CheckEvacuationHost(scope.projectID, serverID, host)
	switch {
	case err != nil:
		writeServerNotFound(w, r)
		return
	case !known:
		writeFault(w, http.StatusNotFound, "itemNotFound", "Compute host "+*host+" not found.")
		return
	case same:
		writeFault(w, http.StatusBadRequest, "badRequest", "The target host can't be the same one.")
		return
	}
	if err := h.servers.Evacuate(scope.actionRequest(), serverID); err != nil {
		writeMoveResult(w, r, "evacuate", err)
		return
	}
	if !scope.version.atLeast(evacuateSharedStorageOption) {
		var adminPass *string
		switch {
		case hasPassword:
			adminPass = &password.text
		case !shared:
			generated := h.servers.GeneratePassword()
			adminPass = &generated
		}
		writeJSON(w, http.StatusOK, map[string]*string{"adminPass": adminPass})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusOK)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L94-L118
func (h handler) forceCompleteMigration(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !scope.version.atLeast(forceCompleteMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	data, ok := readRequestBody(w, r, "migration action")
	if !ok {
		return
	}
	rules := envelopeSchema("force_complete", schema{typeRule("null")})
	if _, ok := readActionBody(w, data, rules); !ok {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:migrations:force_complete")
	if !allowed {
		return
	}
	writeMoveResult(w, r, "force_complete",
		h.service.ForceCompleteMigration(scope.actionRequest(), pathParam(r, "serverID")))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L193-L216
func (h handler) abortMigration(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !scope.version.atLeast(abortMigrationMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:migrations:delete")
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	err := h.service.AbortMigration(scope.actionRequest(), serverID)
	if errors.Is(err, appcompute.ErrServerLocked) {
		err = &appcompute.UnqualifiedStateError{ServerID: serverID}
	}
	writeMoveResult(w, r, "abort live migration", err)
}

func writeMoveResult(w http.ResponseWriter, r *http.Request, action string, err error) {
	var unqualified *appcompute.UnqualifiedStateError
	var unknownHost *appcompute.UnknownComputeHostError
	var notReady *appcompute.NotReadyError
	var stateErr *appcompute.InvalidStateError
	switch {
	case errors.As(err, &unqualified):
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(unqualified.ServerID, action))
	case errors.As(err, &unknownHost), errors.Is(err, appcompute.ErrMigrateToSameHost),
		errors.Is(err, appcompute.ErrComputeServiceBusy):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appvolume.ErrVolumeNotFound):
		writeUnexpectedFault(w, "nova.exception.VolumeNotFound")
	case errors.Is(err, appcompute.ErrMigrateVolumeNotInUse):
		writeUnexpectedFault(w, "nova.exception.InvalidVolume")
	case writeGuestRefusal(w, err):
	case errors.Is(err, appcompute.ErrForbiddenWithShare):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &notReady), errors.As(err, &stateErr), errors.Is(err, appcompute.ErrServiceUnavailable):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	default:
		writeAdminActionResult(w, r, err)
	}
}
