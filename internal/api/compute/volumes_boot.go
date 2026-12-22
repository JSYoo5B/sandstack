package compute

import (
	"bytes"
	"io"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
)

var volumesBootActions = []string{
	"confirmResize", "revertResize", "reboot", "resize", "rebuild", "createImage", "os-start", "os-stop",
	"trigger_crash_dump",
}

type serversBoot struct {
	index, detail, create, show, update, remove, action http.HandlerFunc
}

// registerVolumesBoot serves the servers controller under its old volume boot
// name, with only the actions that controller defines itself.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes_boot.py
func (h handler) registerVolumesBoot(router chi.Router, prefix string, servers serversBoot) {
	boot := prefix + "/os-volumes_boot"
	item := boot + "/{serverID}"
	router.Get(boot, servers.index)
	router.Post(boot, servers.create)
	router.Get(boot+"/detail", servers.detail)
	router.Get(item, servers.show)
	router.Put(item, servers.update)
	router.Delete(item, servers.remove)
	filtered := onlyVolumesBootActions(servers.action)
	router.Post(item+"/action", h.withProject(func(w http.ResponseWriter, r *http.Request, _ requestScope) {
		filtered(w, r)
	}))
}

func onlyVolumesBootActions(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, ok := readLimitedBody(w, r, "server action")
		if !ok {
			return
		}
		if actions, err := readUniqueObject(data); err == nil && len(actions) == 1 {
			for name := range actions {
				if !slices.Contains(volumesBootActions, name) {
					writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+name)
					return
				}
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		next(w, r)
	}
}
