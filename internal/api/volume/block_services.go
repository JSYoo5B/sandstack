package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	servicesIndexPolicy  = "volume_extension:services:index"
	servicesUpdatePolicy = "volume_extension:services:update"
	freezeHostPolicy     = "volume:freeze_host"
	thawHostPolicy       = "volume:thaw_host"
	failoverHostPolicy   = "volume:failover_host"
)

func (h handler) registerBlockServiceRoutes(router chi.Router) {
	router.Get(servicesPath, h.withProject(h.listBlockServices))
	router.Put(servicesPath+"/enable", h.withProject(h.toggleBlockService("enabled", false)))
	router.Put(servicesPath+"/disable", h.withProject(h.toggleBlockService("disabled", true)))
	router.Put(servicesPath+"/disable-log-reason", h.withProject(h.disableBlockServiceWithReason))
	router.Put(servicesPath+"/freeze", h.withProject(h.setBackendFrozen(freezeHostPolicy, true)))
	router.Put(servicesPath+"/thaw", h.withProject(h.setBackendFrozen(thawHostPolicy, false)))
	router.Put(servicesPath+"/failover_host", h.withProject(h.failoverBackend))
}

func (h handler) listBlockServices(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, servicesIndexPolicy) {
		return
	}
	query := map[string]string{}
	if refuseUndecodableQuery(w, r) {
		return
	}
	for _, param := range orderedQuery(r.URL.RawQuery) {
		query[param.key] = param.value
	}
	version := volumeVersion(r)
	bodies := []map[string]any{}
	for _, service := range h.service.BlockServices() {
		if host := query["host"]; host != "" && !app.MatchesServiceHost(service.Host, host) {
			continue
		}
		if binary, ok := query["binary"]; ok && binary != service.Binary {
			continue
		}
		status := "enabled"
		if service.Disabled {
			status = "disabled"
		}
		body := map[string]any{
			"binary":          service.Binary,
			"host":            service.Host,
			"zone":            app.StandardAvailabilityZone,
			"status":          status,
			"state":           "up",
			"updated_at":      service.Updated,
			"disabled_reason": service.DisabledReason,
		}
		if version.AtLeast(3, 7) {
			body["cluster"] = nil
		}
		if service.Binary == app.VolumeServiceTopic {
			body["replication_status"] = service.ReplicationStatus
			body["active_backend_id"] = nil
			body["frozen"] = service.Frozen
			if version.AtLeast(3, 49) {
				body["backend_state"] = nil
				if h.service.VolumeBackendActive() {
					body["backend_state"] = "up"
				}
			}
		}
		bodies = append(bodies, body)
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": bodies})
}

type blockServiceRequest struct {
	Host           string `json:"host"`
	Cluster        string `json:"cluster"`
	Binary         string `json:"binary"`
	Service        string `json:"service"`
	DisabledReason string `json:"disabled_reason"`
}

func (r blockServiceRequest) binaryKey() string {
	if r.Binary != "" {
		return r.Binary
	}
	return r.Service
}

func (h handler) readBlockServiceRequest(
	w http.ResponseWriter, r *http.Request, projectID string, schema jsonSchema,
) (blockServiceRequest, bool) {
	var request blockServiceRequest
	body, ok := readSchemaBody(w, r)
	if !ok || !checkRequestSchema(w, body, schema) || !h.authorize(w, r, projectID, servicesUpdatePolicy) {
		return request, false
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return request, false
	}
	return request, true
}

func writeInvalidInput(w http.ResponseWriter, reason string) {
	writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+reason)
}

func requireHost(w http.ResponseWriter, request blockServiceRequest) bool {
	if request.Host == "" {
		writeInvalidInput(w, "Host field is missing.")
		return false
	}
	return true
}

func writeBlockServiceNotFound(w http.ResponseWriter, request blockServiceRequest) {
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Service "+request.binaryKey()+" could not be found on host "+request.Host+".")
}

// Cinder's enable and disable actions find and save the service without
// changing it.
func (h handler) toggleBlockService(status string, disabled bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		request, ok := h.readBlockServiceRequest(w, r, projectID, toggleServiceSchema)
		if !ok || !requireHost(w, request) {
			return
		}
		if _, err := h.service.FindBlockService(request.Host, request.binaryKey()); err != nil {
			writeBlockServiceNotFound(w, request)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"host":     request.Host,
			"service":  request.Service,
			"binary":   request.Binary,
			"status":   status,
			"disabled": disabled,
		})
	}
}

func (h handler) disableBlockServiceWithReason(w http.ResponseWriter, r *http.Request, projectID string) {
	request, ok := h.readBlockServiceRequest(w, r, projectID, disableReasonSchema)
	if !ok || !requireHost(w, request) {
		return
	}
	if err := h.service.DisableBlockService(request.Host, request.binaryKey(), request.DisabledReason); err != nil {
		writeBlockServiceNotFound(w, request)
		return
	}
	var reason *string
	if request.DisabledReason != "" {
		reason = &request.DisabledReason
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":            request.Host,
		"service":         request.Service,
		"binary":          request.Binary,
		"status":          "disabled",
		"disabled":        true,
		"disabled_reason": reason,
	})
}

func (h handler) clusterOrHost(w http.ResponseWriter, r *http.Request, request *blockServiceRequest) bool {
	if !volumeVersion(r).AtLeast(3, 26) {
		request.Cluster = ""
		return requireHost(w, *request)
	}
	if (request.Cluster == "") == (request.Host == "") {
		writeInvalidInput(w, "One and only one of cluster and host must be set.")
		return false
	}
	return true
}

func (h handler) setBackendFrozen(rule string, frozen bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		request, ok := h.readBlockServiceRequest(w, r, projectID, freezeSchema)
		if !ok || !h.clusterOrHost(w, r, &request) || !h.authorize(w, r, projectID, rule) {
			return
		}
		err := h.service.SetVolumeBackendFrozen(request.Host, request.Cluster, frozen)
		var rejected app.BackendChangeError
		if errors.As(err, &rejected) {
			writeInvalidInput(w, rejected.Reason)
			return
		}
		writeEmptyBody(w, http.StatusOK)
	}
}

func (h handler) failoverBackend(w http.ResponseWriter, r *http.Request, projectID string) {
	request, ok := h.readBlockServiceRequest(w, r, projectID, failoverSchema)
	if !ok || !h.clusterOrHost(w, r, &request) || !h.authorize(w, r, projectID, failoverHostPolicy) {
		return
	}
	err := h.service.FailoverVolumeBackend(request.Host, request.Cluster)
	var rejected app.BackendChangeError
	if errors.As(err, &rejected) {
		writeInvalidInput(w, rejected.Reason)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

var cinderHostSchema = schemaOf(typeIs("string", "null"), minLength(1), maxLength(maxVolumeTextLength),
	matchesPattern(cinderHostSource, cinderHostPattern))

var serviceNameSchema = schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength))

var toggleServiceProperties = []schemaProperty{
	property("binary", serviceNameSchema),
	property("host", cinderHostSchema),
	property("cluster", optionalTextSchema),
	property("service", serviceNameSchema),
}

var toggleServiceSchema = closedObject(toggleServiceProperties, anyOfRequired("binary", "service"))

var disableReasonSchema = closedObject(
	append(toggleServiceProperties[:len(toggleServiceProperties):len(toggleServiceProperties)],
		property("disabled_reason", schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength),
			formatIs("disabled_reason", checkDisabledReasonFormat)))),
	anyOfRequired("binary", "service"))

var freezeSchema = closedObject([]schemaProperty{
	property("cluster", optionalTextSchema),
	property("host", cinderHostSchema),
})

var failoverSchema = closedObject([]schemaProperty{
	property("host", cinderHostSchema),
	property("backend_id", optionalTextSchema),
	property("cluster", optionalTextSchema),
})
