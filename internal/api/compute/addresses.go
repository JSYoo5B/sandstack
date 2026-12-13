package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

func (h handler) listServerAddresses(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:ips:index")
	if !allowed {
		return
	}
	addresses, ok := h.readServerAddresses(w, r, scope)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Addresses map[string][]serverAddress `json:"addresses"`
	}{Addresses: addresses})
}

func (h handler) showServerNetworkAddresses(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:ips:show")
	if !allowed {
		return
	}
	addresses, ok := h.readServerAddresses(w, r, scope)
	if !ok {
		return
	}
	label := pathParam(r, "networkLabel")
	entries, exists := addresses[label]
	if !exists {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Instance is not a member of specified network")
		return
	}
	writeJSON(w, http.StatusOK, map[string][]serverAddress{label: entries})
}

func (h handler) readServerAddresses(
	w http.ResponseWriter, r *http.Request, scope requestScope,
) (map[string][]serverAddress, bool) {
	networks, err := h.servers.Addresses(scope.projectID, pathParam(r, "serverID"))
	if errors.Is(err, appcompute.ErrServerNotFound) {
		writeServerNotFound(w, r)
		return nil, false
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server's addresses.")
		return nil, false
	}
	return serverAddresses(networks, false), true
}
