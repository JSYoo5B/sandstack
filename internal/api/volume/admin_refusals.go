package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	clustersPath            = projectPath + "/clusters"
	manageableVolumesPath   = projectPath + "/manageable_volumes"
	manageableSnapshotsPath = projectPath + "/manageable_snapshots"
	servicesPath            = projectPath + "/os-services"
)

const (
	cinderHostSource = `^[a-zA-Z0-9-._#@:/+\[\]]*$`
	hostnameSource   = `^[a-zA-Z0-9-._#@:/+]*$`
	serviceIDSource  = `^[0-9]*$`
)

var (
	cinderHostPattern = regexp.MustCompile(`^[a-zA-Z0-9\-._#@:/+\[\]]*\n?$`)
	hostnamePattern   = regexp.MustCompile(`^[a-zA-Z0-9\-._#@:/+]*\n?$`)
	serviceIDPattern  = regexp.MustCompile(`^[0-9]*\n?$`)
)

func (h handler) registerAdminRefusalRoutes(router chi.Router) {
	router.Get(clustersPath, h.withProject(fromVersion(3, 7, h.listClusters)))
	router.Get(clustersPath+"/detail", h.withProject(fromVersion(3, 7, h.listClusters)))
	router.Get(clustersPath+"/{clusterName}", h.withProject(fromVersion(3, 7, h.showCluster)))
	router.Put(clustersPath+"/enable", h.withProject(refuseValidBody(7, enableClusterSchema, "clusters:update")))
	router.Put(clustersPath+"/disable", h.withProject(refuseValidBody(7, disableClusterSchema, "clusters:update")))

	listVolumes := fromVersion(3, 8, h.listManageable("volume_extension:list_manageable", "manageable-volumes"))
	router.Get(manageableVolumesPath, h.withProject(listVolumes))
	router.Get(manageableVolumesPath+"/detail", h.withProject(listVolumes))
	router.Post(manageableVolumesPath, h.withProject(manageVolume))
	listSnapshots := fromVersion(3, 8,
		h.listManageable("snapshot_extension:list_manageable", "manageable-snapshots"))
	router.Get(manageableSnapshotsPath, h.withProject(listSnapshots))
	router.Get(manageableSnapshotsPath+"/detail", h.withProject(listSnapshots))
	router.Post(manageableSnapshotsPath, h.withProject(h.manageSnapshot))

	router.Post(projectPath+"/workers/cleanup",
		h.withProject(refuseValidBody(24, workerCleanupSchema, "workers:cleanup")))
	h.registerMissingWorkerActions(router)
	router.Put(servicesPath+"/set-log",
		h.withProject(refuseValidBody(32, setLogSchema, "volume_extension:services:update")))
	router.Put(servicesPath+"/get-log",
		h.withProject(refuseValidBody(32, getLogSchema, "volume_extension:services:update")))
}

// Cinder maps the standard resource routes of workers to a controller that has
// only cleanup, so they answer the API's own 404 rather than the router's.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L314-L317
func (h handler) registerMissingWorkerActions(router chi.Router) {
	missing := h.withProject(func(w http.ResponseWriter, _ *http.Request, _ string) {
		writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundMessage)
	})
	router.Get(projectPath+"/workers", missing)
	router.Post(projectPath+"/workers", missing)
	for _, path := range []string{projectPath + "/workers/cleanup", projectPath + "/workers/{workerID}"} {
		router.Get(path, missing)
		router.Put(path, missing)
		router.Delete(path, missing)
	}
}

func refuseValidBody(minor int, schema jsonSchema, rule string) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		body, ok := readSchemaBody(w, r)
		if !ok || !versionAllows(w, r, 3, minor) || !validateBody(w, body, schema) {
			return
		}
		writePolicyRefusal(w, rule)
	}
}

func manageVolume(w http.ResponseWriter, r *http.Request, _ string) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	schema := manageVolumeSchema
	if volumeVersion(r).AtLeast(3, 16) {
		schema = manageClusterVolumeSchema
	}
	if !validateBody(w, body, schema) || !versionAllows(w, r, 3, 8) {
		return
	}
	writePolicyRefusal(w, "volume_extension:volume_manage")
}

func (h handler) manageSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, manageSnapshotSchema) || !versionAllows(w, r, 3, 8) {
		return
	}
	var request struct {
		Snapshot struct {
			VolumeID string `json:"volume_id"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	volumeID := request.Snapshot.VolumeID
	_, err := h.service.Lookup(projectID, volumeID)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writePolicyRefusal(w, "snapshot_extension:snapshot_manage")
	}
}

func readSchemaBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeFault(w, http.StatusRequestEntityTooLarge, "overLimit", "The request is too large.")
			return nil, false
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Unable to read the request.")
		return nil, false
	}
	contentTypes, typed := r.Header["Content-Type"]
	if len(data) == 0 || !typed {
		return nil, true
	}
	mediaType, _, err := mime.ParseMediaType(strings.Join(contentTypes, ","))
	if err != nil || (mediaType != "application/json" && mediaType != "application/vnd.openstack.volume+json") {
		writeFault(w, http.StatusUnsupportedMediaType, "badMediaType", "Unsupported Content-Type")
		return nil, false
	}
	if !json.Valid(data) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return nil, false
	}
	return data, true
}

func validateBody(w http.ResponseWriter, body json.RawMessage, schema jsonSchema) bool {
	if body == nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return false
	}
	value, ok := decodeValidJSON(bytes.TrimSpace(body))
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return false
	}
	if fault := schema.validate(value); fault != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fault.String())
		return false
	}
	return true
}

var (
	hostnameSchema = schemaOf(typeIs("string", "null"), minLength(1), maxLength(maxVolumeTextLength),
		matchesPattern(hostnameSource, hostnamePattern))
	logBinarySchema = schemaOf(typeIs("string"),
		stringEnum("cinder-scheduler", "cinder-volume", "cinder-backup", "cinder-api", "", "*"))
)

var enableClusterSchema = closedObject([]schemaProperty{
	property("name", nameSchema),
	property("binary", optionalTextSchema),
}, required("name"))

var disableClusterSchema = closedObject([]schemaProperty{
	property("name", nameSchema),
	property("binary", optionalTextSchema),
	property("disabled_reason", schemaOf(typeIs("string", "null"),
		formatIs("disabled_reason", checkDisabledReasonFormat))),
}, required("name"))

var workerCleanupSchema = closedObject([]schemaProperty{
	property("cluster_name", hostnameSchema),
	property("disabled", booleanSchema),
	property("host", hostnameSchema),
	property("is_up", booleanSchema),
	property("binary", schemaOf(stringEnum("cinder-volume", "cinder-scheduler"))),
	property("resource_id", schemaOf(oneOf(schemaOf(typeIs("null")), uuidSchema))),
	property("resource_type", schemaOf(typeIs("string", "null"), maxLength(40))),
	property("service_id", schemaOf(typeIs("integer", "string", "null"),
		matchesPattern(serviceIDSource, serviceIDPattern), maxLength(11))),
})

var setLogSchema = closedObject([]schemaProperty{
	property("binary", logBinarySchema),
	property("server", optionalTextSchema),
	property("prefix", optionalTextSchema),
	property("level", schemaOf(typeIs("string", "null"), formatIs("level", checkLogLevelFormat))),
})

var getLogSchema = closedObject([]schemaProperty{
	property("binary", logBinarySchema),
	property("server", optionalTextSchema),
	property("prefix", optionalTextSchema),
})

var manageVolumeProperties = []schemaProperty{
	property("description", optionalTextSchema),
	property("availability_zone", optionalTextSchema),
	property("bootable", booleanSchema),
	property("volume_type", optionalTextSchema),
	property("name", optionalTextSchema),
	property("host", schemaOf(typeIs("string", "null"), minLength(1), maxLength(maxVolumeTextLength),
		matchesPattern(cinderHostSource, cinderHostPattern))),
	property("ref", schemaOf(typeIs("object", "string"))),
	property("metadata", metadataAllowsNullSchema),
}

var (
	manageVolumeSchema        = actionSchema("volume", closedObject(manageVolumeProperties, required("ref")))
	manageClusterVolumeSchema = actionSchema("volume", closedObject(
		append(slices.Clone(manageVolumeProperties), property("cluster", optionalTextSchema)), required("ref")))
)

var manageSnapshotSchema = envelopeSchema("snapshot", closedObject([]schemaProperty{
	property("description", optionalTextSchema),
	property("metadata", metadataAllowsNullSchema),
	property("name", optionalTextSchema),
	property("volume_id", uuidSchema),
	property("ref", schemaOf(typeIs("object", "null", "string"))),
}, required("ref", "volume_id")))

func checkDisabledReasonFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString || node.value.text == "" {
		return true, nil
	}
	length := utf8.RuneCountInString(pythontext.TrimSpace(node.value.text))
	return length >= 1 && length <= maxVolumeTextLength, nil
}

func checkLogLevelFormat(node schemaNode) (bool, *schemaFault) {
	if slices.Contains([]string{"INFO", "WARNING", "ERROR", "DEBUG"}, strings.ToUpper(node.value.text)) {
		return true, nil
	}
	return false, directFault("Invalid input received: " + node.value.text + " is not a valid log level.")
}
