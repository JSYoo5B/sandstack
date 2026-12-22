package compute

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// registerServerShares answers the share routes, which begin at microversion
// 2.97, above the newest one served.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_shares.py
func (h handler) registerServerShares(router chi.Router, prefix string) {
	missing := h.withProject(func(w http.ResponseWriter, _ *http.Request, _ requestScope) {
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
	})
	shares := prefix + "/servers/{serverID}/shares"
	router.Get(shares, missing)
	router.Post(shares, missing)
	router.Get(shares+"/{shareID}", missing)
	router.Delete(shares+"/{shareID}", missing)
}
