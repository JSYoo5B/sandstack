package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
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
)

type handler struct {
	service         *app.Service
	projectForToken func(string) (string, error)
	userForToken    func(string) (string, error)
	tokenContext    func(string) (appidentity.TokenContext, error)
	projectExists   func(string) bool
	policy          *app.Policy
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
	tokenContext func(string) (appidentity.TokenContext, error),
	projectExists func(string) bool,
	policy *app.Policy,
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
	maxVersion Version,
) {
	h := handler{
		service:         service,
		projectForToken: projectForToken,
		userForToken:    userForToken,
		tokenContext:    tokenContext,
		projectExists:   projectExists,
		policy:          policy,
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
		h.registerBackupRecordRoutes,
		h.registerTransferRoutes,
		h.registerSummaryRoutes,
		h.registerMessageRoutes,
		h.registerAdminRefusalRoutes,
		h.registerBlockServiceRoutes,
		h.registerResourceFilterRoutes,
		h.registerAttachmentRoutes,
		h.registerGroupRoutes,
		h.registerQuotaRoutes,
		h.registerQuotaClassRoutes,
		h.registerDefaultTypeRoutes,
		h.registerQoSSpecsRoutes,
		h.registerSchedulerRoutes,
		h.registerExtensionRoutes,
	} {
		register(projectOptionalRouter{router})
	}
}

func (h handler) registerCatalogRoutes(router chi.Router) {
	router.Get(projectPath+"/os-availability-zone", h.withAnyScope(h.listAvailabilityZones))
	router.Get(projectPath+"/limits", h.withProject(h.showLimits))
	router.Get(projectPath+"/types", h.withProject(h.listVolumeTypes))
	router.Get(projectPath+"/types/{typeID}", h.withProject(h.showVolumeType))
	router.Get(projectPath+"/types/{typeID}/extra_specs", h.withProject(h.listVolumeTypeExtraSpecs))
	router.Get(projectPath+"/types/{typeID}/extra_specs/{key}", h.withProject(h.showVolumeTypeExtraSpec))
	h.registerTypeManageRoutes(router)
}

func (h handler) registerVolumeRoutes(router chi.Router) {
	router.Get(volumesPath, h.withProject(h.listVolumes(false)))
	router.Get(volumesPath+"/detail", h.withProject(h.listVolumes(true)))
	router.Post(volumesPath, h.withOwningProject(h.createVolume))
	router.Get(volumePath, h.withProject(h.asVolumeOwner(h.showVolume)))
	router.Put(volumePath, h.withProject(h.asVolumeOwner(h.updateVolume)))
	router.Delete(volumePath, h.withProject(h.asVolumeOwner(h.deleteVolumeByVersion)))
	router.Post(volumePath+"/action", h.withProject(h.volumeAction))
	metadata := volumePath + "/metadata"
	router.Get(metadata, h.withProject(h.asVolumeOwner(h.showVolumeMetadata)))
	router.Put(metadata, h.withProject(h.asVolumeOwner(
		h.changeVolumeMetadata(h.service.ReplaceVolumeMetadata, true, volumeMetadataUpdatePolicy))))
	router.Post(metadata, h.withProject(h.asVolumeOwner(
		h.changeVolumeMetadata(h.service.MergeVolumeMetadata, false, volumeMetadataCreatePolicy))))
	h.registerMetadataItems(router, metadata, h.volumeMetadataItems(), h.asVolumeOwner)
	h.registerVolumeEncryptionRoutes(router)
}

func (h handler) registerSnapshotRoutes(router chi.Router) {
	router.Get(snapshotsPath, h.withProject(h.listSnapshots(false)))
	router.Get(snapshotsPath+"/detail", h.withProject(h.listSnapshots(true)))
	router.Post(snapshotsPath, h.withOwningProject(h.createSnapshot))
	router.Get(snapshotPath, h.withProject(h.asSnapshotOwner(h.showSnapshot)))
	router.Put(snapshotPath, h.withProject(h.asSnapshotOwner(h.updateSnapshot)))
	router.Delete(snapshotPath, h.withProject(h.asSnapshotOwner(h.deleteSnapshot)))
	router.Post(snapshotPath+"/action", h.withProject(h.snapshotAction))
	metadata := snapshotPath + "/metadata"
	router.Get(metadata, h.withProject(h.asSnapshotOwner(h.showSnapshotMetadata)))
	router.Put(metadata, h.withProject(h.asSnapshotOwner(h.changeSnapshotMetadata(h.service.ReplaceSnapshotMetadata))))
	router.Post(metadata, h.withProject(h.asSnapshotOwner(h.changeSnapshotMetadata(h.service.MergeSnapshotMetadata))))
	h.registerMetadataItems(router, metadata, h.snapshotMetadataItems(), h.asSnapshotOwner)
}

func (h handler) registerBackupRoutes(router chi.Router) {
	router.Get(backupsPath, h.withProject(h.listBackups(false)))
	router.Get(backupsPath+"/detail", h.withProject(h.listBackups(true)))
	router.Post(backupsPath, h.withOwningProject(h.createBackup))
	router.Get(backupPath, h.withProject(h.asBackupOwner(h.showBackup)))
	router.Put(backupPath, h.withProject(fromVersion(3, 9, h.asBackupOwner(h.updateBackup))))
	router.Delete(backupPath, h.withProject(h.asBackupOwner(h.deleteBackup)))
	router.Post(backupPath+"/restore", h.withOwningProject(h.restoreBackup))
	router.Post(backupPath+"/action", h.withProject(h.backupAction))
}

func (h handler) registerTransferRoutes(router chi.Router) {
	for _, collection := range []string{transferCollection, volumeTransferCollection} {
		current := collection == volumeTransferCollection
		transfersPath := projectPath + "/" + collection
		transferPath := transfersPath + "/{transferID}"
		router.Get(transfersPath, h.withProject(h.listTransfers(false, current)))
		router.Get(transfersPath+"/detail", h.withProject(h.listTransfers(true, current)))
		router.Post(transfersPath, h.withProject(h.createTransfer(current)))
		router.Get(transferPath, h.withProject(h.asTransferOwner(h.showTransfer)))
		router.Delete(transferPath, h.withProject(h.asTransferOwner(h.deleteTransfer)))
		router.Post(transferPath+"/accept", h.withOwningProject(h.acceptTransfer))
	}
}

func (h handler) registerMetadataItems(
	router chi.Router, collection string, items metadataItemTarget, owner func(projectHandler) projectHandler,
) {
	item := collection + "/{key}"
	router.Get(item, withRoutableMetadataKey(h.withProject(owner(items.show))))
	router.Put(item, withRoutableMetadataKey(h.withProject(owner(items.update))))
	router.Delete(item, withRoutableMetadataKey(h.withProject(owner(items.delete))))
}

// projectlessAccess tells which domain- and system-scoped tokens a route serves.
type projectlessAccess int

const (
	projectlessRefused projectlessAccess = iota
	projectlessAdmin
	projectlessAny
)

// withProject passes an administrator's domain- or system-scoped token on with
// an empty project, as Cinder's context has none.
func (h handler) withProject(next projectHandler) http.HandlerFunc {
	return h.withScope(next, projectlessAdmin)
}

// withOwningProject serves routes that store a record owned by the token's project.
func (h handler) withOwningProject(next projectHandler) http.HandlerFunc {
	return h.withScope(next, projectlessRefused)
}

// withAnyScope serves routes that Cinder answers without a rule or a project.
func (h handler) withAnyScope(next projectHandler) http.HandlerFunc {
	return h.withScope(next, projectlessAny)
}

func (h handler) withScope(next projectHandler, access projectlessAccess) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.identifyResponse(w)
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w)
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		projectless := errors.Is(err, appidentity.ErrProjectScopeRequired)
		if !projectless && (err != nil || projectID == "") {
			writeUnauthorized(w)
			return
		}
		token, err := h.tokenContext(tokens[0])
		if err != nil {
			writeUnauthorized(w)
			return
		}
		if projectless && token.DomainID == "" && !token.System {
			writeProjectRequired(w)
			return
		}
		r = withCredentials(r, requestCredentials(token))
		r, ok := acceptVersion(w, r, h.maxVersion)
		if !ok {
			return
		}
		urlProject, inPath := routeProject(r)
		if inPath && urlProject != projectID {
			if missing, ok := r.Context().Value(missingMethodKey{}).(projectHandler); ok {
				missing(w, r, projectID)
				return
			}
			if !acceptMismatchedBody(w, r) {
				return
			}
			writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request url")
			return
		}
		if projectless && access != projectlessAny && (access == projectlessRefused || !h.isAdmin(r)) {
			writeProjectRequired(w)
			return
		}
		if inPath {
			r = withLinkProject(r, projectID)
		}
		next(w, r, projectID)
	}
}

// The request ID filter precedes authentication, and faults repeat its ID.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/etc/cinder/api-paste.ini#L15
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L1326-L1372
func (h handler) identifyResponse(w http.ResponseWriter) {
	requestID := h.newRequestID()
	w.Header().Set("X-Openstack-Request-Id", requestID)
	w.Header().Set("X-Compute-Request-Id", requestID)
}

func writeProjectRequired(w http.ResponseWriter) {
	writeFault(w, http.StatusForbidden, "forbidden", "A project-scoped token is required.")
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
	authtoken.WriteRefusal(w, "Keystone")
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
