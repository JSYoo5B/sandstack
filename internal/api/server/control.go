package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/sandbox"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
)

func registerControlRoutes(
	router chi.Router,
	state *sandbox.State,
	adminToken string,
	register ...func(chi.Router),
) {
	router.Route("/_sandstack", func(router chi.Router) {
		router.Get("/health", noContent)
		router.Get("/ready", noContent)

		controls := router.With(requireAdminToken(adminToken))
		controls.Post("/reset", func(w http.ResponseWriter, r *http.Request) {
			state.Reset()
			noContent(w, r)
		})
		controls = controls.With(guardSandboxState(state))
		for _, route := range register {
			route(controls)
		}
	})
}

const maxConsoleOutput = 1 << 20

func registerComputeControls(router chi.Router, service *appcompute.Service, servers *appcompute.Servers) {
	const serverPath = "/compute/servers/{resourceID}"
	registerFixtureControl(router, serverPath+"/fault", "Server not found", service.SetFault)
	registerFixtureControl(router, serverPath+"/stale-detail", "Server not found", service.SetStaleDetail)
	registerFixtureControl(router, serverPath+"/unavailable-detail", "Server not found", service.SetUnavailableDetail)
	setConsole := func(w http.ResponseWriter, r *http.Request) {
		var output []byte
		if r.Method == http.MethodPut {
			var err error
			output, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxConsoleOutput))
			var sizeError *http.MaxBytesError
			if errors.As(err, &sizeError) {
				w.Header().Set("Connection", "close")
				http.Error(w, "Console output must be at most 1 MiB", http.StatusRequestEntityTooLarge)
				return
			}
			if err != nil {
				http.Error(w, "Unable to read console output", http.StatusBadRequest)
				return
			}
		}
		if err := service.SetConsoleOutput(controlPathParam(r, "resourceID"), output); err != nil {
			http.Error(w, "Server not found", http.StatusNotFound)
			return
		}
		noContent(w, r)
	}
	router.Put(serverPath+"/console-output", setConsole)
	router.Delete(serverPath+"/console-output", setConsole)
	holdBuilds := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldBuilds(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/compute/hold-builds", holdBuilds)
	router.Delete("/compute/hold-builds", holdBuilds)
	finishBuild := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := servers.FinishBuild(controlPathParam(r, "resourceID"), failed)
			switch {
			case errors.Is(err, appcompute.ErrServerNotFound):
				http.Error(w, "Server not found", http.StatusNotFound)
			case errors.Is(err, appcompute.ErrBuildNotPending):
				http.Error(w, "Server build cannot change to the requested outcome", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the server build", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put(serverPath+"/complete-create", finishBuild(false))
	router.Put(serverPath+"/fail-create", finishBuild(true))
	holdActions := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldActions(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/compute/hold-actions", holdActions)
	router.Delete("/compute/hold-actions", holdActions)
	finishAction := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := servers.FinishAction(controlPathParam(r, "resourceID"), failed)
			switch {
			case errors.Is(err, appcompute.ErrServerNotFound):
				http.Error(w, "Server not found", http.StatusNotFound)
			case errors.Is(err, appcompute.ErrActionNotPending):
				http.Error(w, "Server has no pending action", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the server action", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put(serverPath+"/complete-action", finishAction(false))
	router.Put(serverPath+"/fail-action", finishAction(true))
	holdImages := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldImages(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/compute/hold-images", holdImages)
	router.Delete("/compute/hold-images", holdImages)
	finishImage := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := servers.FinishImage(controlPathParam(r, "resourceID"), failed)
			switch {
			case errors.Is(err, appcompute.ErrServerNotFound):
				http.Error(w, "Server not found", http.StatusNotFound)
			case errors.Is(err, appcompute.ErrSnapshotNotPending):
				http.Error(w, "Server has no pending image", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the server image", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put(serverPath+"/complete-image", finishImage(false))
	router.Put(serverPath+"/fail-image", finishImage(true))
}

func registerNetworkControls(router chi.Router, service *appnetwork.Service, projectExists func(string) bool) {
	registerNetworkQuotaControls(router, service, projectExists)
	registerFixtureControl(
		router, "/network/projects/{resourceID}/unavailable-list", "Project not found",
		func(projectID string, enabled bool) error {
			if !projectExists(projectID) {
				return errors.New("project not found")
			}
			service.SetUnavailableList(projectID, enabled)
			return nil
		},
	)
	registerFixtureControl(
		router, "/network/projects/{resourceID}/ports/unavailable-list", "Project not found",
		func(projectID string, enabled bool) error {
			if !projectExists(projectID) {
				return errors.New("project not found")
			}
			service.SetPortListUnavailable(projectID, enabled)
			return nil
		},
	)
	registerFixtureControl(
		router, "/network/projects/{resourceID}/subnets/unavailable-list", "Project not found",
		func(projectID string, enabled bool) error {
			if !projectExists(projectID) {
				return errors.New("project not found")
			}
			service.SetSubnetListUnavailable(projectID, enabled)
			return nil
		},
	)
	registerFixtureControl(
		router, "/network/ports/{resourceID}/unavailable-update", "Port not found", service.SetPortUpdateUnavailable,
	)
	const networkPath = "/network/networks/{resourceID}"
	registerFixtureControl(
		router, "/network/floatingips/{resourceID}/unavailable-detail", "Floating IP not found", service.SetFloatingIPUnavailableDetail,
	)
	registerFixtureControl(router, networkPath+"/fault", "Network not found", service.SetDown)
	registerFixtureControl(router, networkPath+"/stale-detail", "Network not found", service.SetStaleDetail)
	registerFixtureControl(
		router, networkPath+"/unavailable-detail", "Network not found", service.SetUnavailableDetail,
	)
}

func registerImageControls(router chi.Router, service *appimage.Service, projectExists func(string) bool) {
	const imagePath = "/image/images/{resourceID}"
	registerFixtureControl(router, imagePath+"/unavailable-detail", "Image not found", service.SetUnavailableDetail)
	registerDataControl := func(path string, set func(string, bool) error) {
		handle := func(w http.ResponseWriter, r *http.Request) {
			err := set(controlPathParam(r, "resourceID"), r.Method == http.MethodPut)
			switch {
			case errors.Is(err, appimage.ErrImageNotFound):
				http.Error(w, "Image not found", http.StatusNotFound)
			case errors.Is(err, appimage.ErrImageHasNoData):
				http.Error(w, "Image has no data", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to change the image", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
		router.Put(path, handle)
		router.Delete(path, handle)
	}
	registerDataControl(imagePath+"/deactivated", service.SetDeactivated)
	registerDataControl(imagePath+"/unavailable-download", service.SetUnavailableDownload)
	registerImageImportControls(router, service)
	registerFixtureControl(
		router, "/image/projects/{resourceID}/unavailable-list", "Project not found",
		func(projectID string, enabled bool) error {
			if !projectExists(projectID) {
				return errors.New("project not found")
			}
			service.SetUnavailableList(projectID, enabled)
			return nil
		},
	)
}

func registerVolumeControls(router chi.Router, service *appvolume.Service, projectExists func(string) bool) {
	const volumePath = "/volume/volumes/{resourceID}"
	registerFixtureControl(
		router, "/volume/projects/{resourceID}/unavailable-list", "Project not found",
		func(projectID string, enabled bool) error {
			if !projectExists(projectID) {
				return errors.New("project not found")
			}
			service.SetUnavailableList(projectID, enabled)
			return nil
		},
	)
	registerFixtureControl(router, volumePath+"/stale-detail", "Volume not found", service.SetStaleDetail)
	registerFixtureControl(router, volumePath+"/unavailable-detail", "Volume not found", service.SetUnavailableDetail)
	setFault := func(w http.ResponseWriter, r *http.Request) {
		err := service.SetFailed(controlPathParam(r, "resourceID"), r.Method == http.MethodPut)
		switch {
		case errors.Is(err, appvolume.ErrVolumeNotFound):
			http.Error(w, "Volume not found", http.StatusNotFound)
		case errors.Is(err, appvolume.ErrVolumeStateConflict):
			http.Error(w, "Volume fault cannot be changed in its current state", http.StatusConflict)
		case err != nil:
			http.Error(w, "Unable to change volume fault", http.StatusInternalServerError)
		default:
			noContent(w, r)
		}
	}
	router.Put(volumePath+"/fault", setFault)
	router.Delete(volumePath+"/fault", setFault)
	router.Put(volumePath+"/complete-create", func(w http.ResponseWriter, r *http.Request) {
		err := service.CompleteCreation(controlPathParam(r, "resourceID"))
		switch {
		case errors.Is(err, appvolume.ErrVolumeNotFound):
			http.Error(w, "Volume not found", http.StatusNotFound)
		case errors.Is(err, appvolume.ErrVolumeStateConflict), errors.As(err, new(appvolume.QuotaExceededError)):
			http.Error(w, "Volume creation cannot be completed in its current state", http.StatusConflict)
		case err != nil:
			http.Error(w, "Unable to complete volume creation", http.StatusInternalServerError)
		default:
			noContent(w, r)
		}
	})
	registerSnapshotControls(router, service)
	registerBackupControls(router, service)
	registerVolumeExtensionControls(router, service)
	registerVolumeReimageControls(router, service)
	registerVolumeRevertControls(router, service)
	registerVolumeMigrationControls(router, service)
}

func registerFixtureControl(router chi.Router, path, notFound string, set func(string, bool) error) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		if err := set(controlPathParam(r, "resourceID"), r.Method == http.MethodPut); err != nil {
			http.Error(w, notFound, http.StatusNotFound)
			return
		}
		noContent(w, r)
	}
	router.Put(path, handle)
	router.Delete(path, handle)
}

func requireAdminToken(adminToken string) func(http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(adminToken))
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !validAdminToken(r.Header.Values("X-SandStack-Admin-Token"), expected) {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func validAdminToken(values []string, expected [sha256.Size]byte) bool {
	if len(values) != 1 {
		return false
	}
	provided := sha256.Sum256([]byte(values[0]))
	return subtle.ConstantTimeCompare(provided[:], expected[:]) == 1
}

func noContent(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
