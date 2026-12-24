package compute

import (
	"bytes"
	"io"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
)

const volumesBootRemovedVersion = 103

var volumesBootActions = []string{
	"confirmResize", "revertResize", "reboot", "resize", "rebuild", "createImage", "os-start", "os-stop",
	"trigger_crash_dump",
}

type scopedHandler = func(http.ResponseWriter, *http.Request, requestScope)

type serversBoot struct {
	index, detail, create, show, update, remove, action scopedHandler
}

// registerVolumesBoot serves the servers controller under its old volume boot
// name, with only the actions that controller defines itself.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes_boot.py
func (h handler) registerVolumesBoot(router chi.Router, prefix string, servers serversBoot) {
	boot := prefix + "/os-volumes_boot"
	item := boot + "/{serverID}"
	route := func(next scopedHandler) http.HandlerFunc {
		return h.withProject(removedVolumesBoot(next))
	}
	router.Get(boot, route(servers.index))
	router.Post(boot, route(servers.create))
	router.Get(boot+"/detail", route(servers.detail))
	router.Get(item, route(servers.show))
	router.Put(item, route(servers.update))
	router.Delete(item, route(servers.remove))
	router.Post(item+"/action", h.withProject(onlyVolumesBootActions(servers.action)))
}

// removedVolumesBoot answers as Nova does for a method without the requested
// version, after it has read the body.
func removedVolumesBoot(next scopedHandler) scopedHandler {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if !scope.version.atLeast(volumesBootRemovedVersion) {
			next(w, r, scope)
			return
		}
		data, ok := readRequestBody(w, r, "removed resource")
		if !ok {
			return
		}
		if (r.Method == http.MethodPost || r.Method == http.MethodPut) && len(data) > 0 {
			if _, err := decodePython(data); err != nil {
				writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
				return
			}
		}
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
	}
}

func onlyVolumesBootActions(next scopedHandler) scopedHandler {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		data, ok := readRequestBody(w, r, "server action")
		if !ok {
			return
		}
		removed := scope.version.atLeast(volumesBootRemovedVersion)
		actions, err := readUniqueObject(data)
		if err == nil && len(actions) == 1 {
			for name := range actions {
				if !slices.Contains(volumesBootActions, name) {
					writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+name)
					return
				}
			}
		}
		if removed {
			if err != nil || len(actions) != 1 {
				writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
				return
			}
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		next(w, r, scope)
	}
}
