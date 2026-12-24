package volume

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/go-chi/chi/v5"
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
	router.Put(clustersPath+"/enable", h.withProject(h.updateCluster(enableClusterSchema)))
	router.Put(clustersPath+"/disable", h.withProject(h.updateCluster(disableClusterSchema)))

	listVolumes := fromVersion(3, 8, h.listManageable("volume_extension:list_manageable", "manageable-volumes"))
	router.Get(manageableVolumesPath, h.withProject(listVolumes))
	router.Get(manageableVolumesPath+"/detail", h.withProject(listVolumes))
	router.Post(manageableVolumesPath, h.withOwningProject(h.manageVolumeAt(8)))
	listSnapshots := fromVersion(3, 8,
		h.listManageable("snapshot_extension:list_manageable", manageableSnapshotsMember))
	router.Get(manageableSnapshotsPath, h.withProject(listSnapshots))
	router.Get(manageableSnapshotsPath+"/detail", h.withProject(listSnapshots))
	router.Post(manageableSnapshotsPath, h.withOwningProject(h.manageSnapshotAt(8)))

	for _, alias := range []struct {
		path         string
		list, create projectHandler
	}{
		{
			volumeManagePath,
			h.listManageable("volume_extension:list_manageable", "manageable-volumes"),
			h.manageVolumeAt(0),
		},
		{
			snapshotManagePath,
			h.listManageable("snapshot_extension:list_manageable", manageableSnapshotsMember),
			h.manageSnapshotAt(0),
		},
	} {
		router.Get(alias.path, h.withProject(alias.list))
		router.Get(alias.path+"/detail", h.withProject(alias.list))
		router.Post(alias.path, h.withOwningProject(alias.create))
	}

	router.Post(projectPath+"/workers/cleanup", h.withProject(h.cleanupWorkers))
	h.registerMissingWorkerActions(router)
	router.Put(servicesPath+"/set-log", h.withProject(h.setLogLevels))
	router.Put(servicesPath+"/get-log", h.withProject(h.getLogLevels))
}

// Cinder maps the standard resource routes of workers to a controller that has
// only cleanup, so they answer the API's own 404 rather than the router's.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L314-L317
func (h handler) registerMissingWorkerActions(router chi.Router) {
	missing := h.withMissingMethod(func(w http.ResponseWriter, _ *http.Request, _ string) {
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

func readSchemaBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeBodyTooLarge(w, r)
			return nil, false
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Unable to read the request.")
		return nil, false
	}
	data, ok := typedBody(w, r, data)
	if !ok || data == nil {
		return nil, ok
	}
	if !json.Valid(data) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return nil, false
	}
	return data, true
}

// acceptMismatchedBody applies the body checks that Cinder makes before it
// compares the project ID in the path with the token's.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L840-L901
func acceptMismatchedBody(w http.ResponseWriter, r *http.Request) bool {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return false
	}
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/action") {
		return true
	}
	if body == nil {
		writeNoSuchAction(w, "None")
		return false
	}
	switch action, status := peekAction(body); status {
	case http.StatusOK:
		if names := routeActions(r); names != nil && !slices.Contains(names, action) {
			writeNoSuchAction(w, action)
			return false
		}
		return true
	case http.StatusNotFound:
		writeResourceNotFound(w, r, "")
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
	}
	return false
}

func checkSchemaBody(w http.ResponseWriter, body []byte, schema jsonSchema) (*jsonValue, bool) {
	if !requireBody(w, body) {
		return nil, false
	}
	value, ok := decodeJSONValue(body)
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return nil, false
	}
	if fault := schema.validate(value); fault != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fault.String())
		return nil, false
	}
	return value, true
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
	property("description", descriptionSchema),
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
	property("description", descriptionSchema),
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
