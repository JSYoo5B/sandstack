package compute

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

func (h handler) listServerAddresses(w http.ResponseWriter, r *http.Request, scope requestScope) {
	addresses, ok := h.readServerAddresses(w, r, scope)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Addresses map[string][]serverAddress `json:"addresses"`
	}{Addresses: addresses})
}

func (h handler) showServerNetworkAddresses(w http.ResponseWriter, r *http.Request, scope requestScope) {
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
	networks, err := h.servers.Addresses(scope.projectID, chi.URLParam(r, "serverID"))
	if errors.Is(err, appcompute.ErrServerNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The server could not be found.")
		return nil, false
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server's addresses.")
		return nil, false
	}
	return serverAddresses(networks, false), true
}
