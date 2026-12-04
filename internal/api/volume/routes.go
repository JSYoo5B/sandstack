package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	serviceRoot = "/volume"
	// Path is the versioned base path of the Block Storage service.
	Path = serviceRoot + "/v3"
)

const (
	projectPath   = Path + "/{projectID}"
	volumesPath   = projectPath + "/volumes"
	volumePath    = volumesPath + "/{volumeID}"
	snapshotsPath = projectPath + "/snapshots"
	snapshotPath  = snapshotsPath + "/{snapshotID}"
	backupsPath   = projectPath + "/backups"
	backupPath    = backupsPath + "/{backupID}"
	transfersPath = projectPath + "/" + transferCollection
	transferPath  = transfersPath + "/{transferID}"
)

type handler struct {
	service         *app.Service
	projectForToken func(string) (string, error)
	userForToken    func(string) (string, error)
	endpointURL     func(*http.Request, string) string
	newRequestID    func() string
	maxVersion      Version
}

type projectHandler func(http.ResponseWriter, *http.Request, string)

// Register installs the supported project-qualified Block Storage operations
// and negotiates microversions up to maxVersion.
func Register(
	router chi.Router,
	service *app.Service,
	projectForToken func(string) (string, error),
	userForToken func(string) (string, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
	maxVersion Version,
) {
	h := handler{
		service:         service,
		projectForToken: projectForToken,
		userForToken:    userForToken,
		endpointURL:     endpointURL,
		newRequestID:    newRequestID,
		maxVersion:      maxVersion,
	}
	for _, register := range []func(chi.Router){
		h.registerVersionRoutes,
		h.registerCatalogRoutes,
		h.registerVolumeRoutes,
		h.registerSnapshotRoutes,
		h.registerBackupRoutes,
		h.registerTransferRoutes,
		h.registerSummaryRoutes,
		h.registerMessageRoutes,
		h.registerAdminRefusalRoutes,
		h.registerResourceFilterRoutes,
		h.registerAttachmentRoutes,
		h.registerGroupRoutes,
		h.registerQuotaRoutes,
	} {
		register(router)
	}
}

func (h handler) registerCatalogRoutes(router chi.Router) {
	router.Get(projectPath+"/os-availability-zone", h.withProject(h.listAvailabilityZones))
	router.Get(projectPath+"/limits", h.withProject(h.showLimits))
	router.Get(projectPath+"/types", h.withProject(h.listVolumeTypes))
	router.Get(projectPath+"/types/{typeID}", h.withProject(h.showVolumeType))
	router.Get(projectPath+"/types/{typeID}/extra_specs", h.withProject(h.listVolumeTypeExtraSpecs))
	router.Get(projectPath+"/types/{typeID}/extra_specs/{key}", h.withProject(h.showVolumeTypeExtraSpec))
	router.Post(projectPath+"/types/{typeID}/extra_specs",
		h.withProject(refusePolicy("volume_extension:types_extra_specs:create")))
	router.Put(projectPath+"/types/{typeID}/extra_specs/{key}",
		h.withProject(refusePolicy("volume_extension:types_extra_specs:update")))
	router.Delete(projectPath+"/types/{typeID}/extra_specs/{key}",
		h.withProject(refusePolicy("volume_extension:types_extra_specs:delete")))
}

func (h handler) registerVolumeRoutes(router chi.Router) {
	router.Get(volumesPath, h.withProject(h.listVolumes(false)))
	router.Get(volumesPath+"/detail", h.withProject(h.listVolumes(true)))
	router.Post(volumesPath, h.withProject(h.createVolume))
	router.Get(volumePath, h.withProject(h.showVolume))
	router.Put(volumePath, h.withProject(h.updateVolume))
	router.Delete(volumePath, h.withProject(h.deleteVolumeByVersion))
	router.Post(volumePath+"/action", h.withProject(h.volumeAction))
	metadata := volumePath + "/metadata"
	router.Get(metadata, h.withProject(h.showVolumeMetadata))
	router.Put(metadata, h.withProject(h.changeVolumeMetadata(h.service.ReplaceVolumeMetadata, true)))
	router.Post(metadata, h.withProject(h.changeVolumeMetadata(h.service.MergeVolumeMetadata, false)))
	h.registerMetadataItems(router, metadata, volumeMetadataItems(h.service))
}

func (h handler) registerSnapshotRoutes(router chi.Router) {
	router.Get(snapshotsPath, h.withProject(h.listSnapshots(false)))
	router.Get(snapshotsPath+"/detail", h.withProject(h.listSnapshots(true)))
	router.Post(snapshotsPath, h.withProject(h.createSnapshot))
	router.Get(snapshotPath, h.withProject(h.showSnapshot))
	router.Put(snapshotPath, h.withProject(h.updateSnapshot))
	router.Delete(snapshotPath, h.withProject(h.deleteSnapshot))
	metadata := snapshotPath + "/metadata"
	router.Get(metadata, h.withProject(h.showSnapshotMetadata))
	router.Put(metadata, h.withProject(changeSnapshotMetadata(h.service.ReplaceSnapshotMetadata)))
	router.Post(metadata, h.withProject(changeSnapshotMetadata(h.service.MergeSnapshotMetadata)))
	h.registerMetadataItems(router, metadata, snapshotMetadataItems(h.service))
}

func (h handler) registerBackupRoutes(router chi.Router) {
	router.Get(backupsPath, h.withProject(h.listBackups(false)))
	router.Get(backupsPath+"/detail", h.withProject(h.listBackups(true)))
	router.Post(backupsPath, h.withProject(h.createBackup))
	router.Get(backupPath, h.withProject(h.showBackup))
	router.Put(backupPath, h.withProject(fromVersion(3, 9, h.updateBackup)))
	router.Delete(backupPath, h.withProject(h.deleteBackup))
	router.Post(backupPath+"/restore", h.withProject(h.restoreBackup))
}

func (h handler) registerTransferRoutes(router chi.Router) {
	router.Get(transfersPath, h.withProject(h.listTransfers(false)))
	router.Get(transfersPath+"/detail", h.withProject(h.listTransfers(true)))
	router.Post(transfersPath, h.withProject(h.createTransfer))
	router.Get(transferPath, h.withProject(h.showTransfer))
	router.Delete(transferPath, h.withProject(h.deleteTransfer))
	router.Post(transferPath+"/accept", h.withProject(h.acceptTransfer))
}

func (h handler) registerMetadataItems(router chi.Router, collection string, items metadataItemTarget) {
	item := collection + "/{key}"
	router.Get(item, withRoutableMetadataKey(h.withProject(items.show)))
	router.Put(item, withRoutableMetadataKey(h.withProject(items.update)))
	router.Delete(item, withRoutableMetadataKey(h.withProject(items.delete)))
}

func (h handler) withProject(next projectHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w)
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		if errors.Is(err, appidentity.ErrProjectScopeRequired) {
			writeFault(w, http.StatusForbidden, "forbidden", "A project-scoped token is required.")
			return
		}
		if err != nil || projectID == "" {
			writeUnauthorized(w)
			return
		}
		r, ok := acceptVersion(w, r, h.maxVersion)
		if !ok {
			return
		}
		if pathParam(r, "projectID") != projectID {
			writeFault(w, http.StatusBadRequest, "badRequest", "The URL project does not match the token's project.")
			return
		}
		requestID := h.newRequestID()
		w.Header().Set("X-Openstack-Request-Id", requestID)
		w.Header().Set("X-Compute-Request-Id", requestID)
		next(w, r, projectID)
	}
}

func (h handler) requestUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	userID, err := h.userForToken(r.Header.Get("X-Auth-Token"))
	if err != nil || userID == "" {
		writeUnauthorized(w)
		return "", false
	}
	return userID, true
}

type httpFault struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Keystone")
	writeFault(w, http.StatusUnauthorized, "unauthorized", "A valid authentication token is required.")
}

func writeFault(w http.ResponseWriter, code int, kind, message string) {
	writeJSON(w, code, map[string]httpFault{kind: {Code: code, Message: message}})
}

func writeEmptyJSON(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
}

func writeEmptyBody(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("X-Compute-Request-Id")
	w.WriteHeader(status)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
