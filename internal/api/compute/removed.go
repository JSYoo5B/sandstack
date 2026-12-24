package compute

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/routes.py
func (h handler) registerRemovedResources(router chi.Router, prefix string) {
	gone := h.withProject(h.showRemovedResource)
	routes := []struct {
		path    string
		methods []string
	}{
		{"/os-agents", []string{http.MethodGet, http.MethodPost}},
		{"/os-agents/{id}", []string{http.MethodPut, http.MethodDelete}},
		{"/os-cells", []string{http.MethodGet, http.MethodPost}},
		{"/os-cells/capacities", []string{http.MethodGet}},
		{"/os-cells/detail", []string{http.MethodGet}},
		{"/os-cells/info", []string{http.MethodGet}},
		{"/os-cells/sync_instances", []string{http.MethodPost}},
		{"/os-cells/{id}", []string{http.MethodGet, http.MethodPut, http.MethodDelete}},
		{"/os-cells/{id}/capacities", []string{http.MethodGet}},
		{"/os-certificates", []string{http.MethodPost}},
		{"/os-certificates/{id}", []string{http.MethodGet}},
		{"/os-cloudpipe", []string{http.MethodGet, http.MethodPost}},
		{"/os-cloudpipe/{id}", []string{http.MethodPut}},
		{"/os-fixed-ips/{id}", []string{http.MethodGet}},
		{"/os-floating-ip-dns", []string{http.MethodGet}},
		{"/os-floating-ip-dns/{id}", []string{http.MethodPut, http.MethodDelete}},
		{"/os-floating-ip-dns/{domainID}/entries/{id}",
			[]string{http.MethodGet, http.MethodPut, http.MethodDelete}},
		{"/os-floating-ips-bulk", []string{http.MethodGet, http.MethodPost}},
		{"/os-floating-ips-bulk/{id}", []string{http.MethodGet, http.MethodPut}},
		{"/os-fping", []string{http.MethodGet}},
		{"/os-fping/{id}", []string{http.MethodGet}},
		{"/os-networks", []string{http.MethodPost}},
		{"/os-networks/add", []string{http.MethodPost}},
		{"/os-networks/{id}", []string{http.MethodDelete}},
		{"/os-security-group-default-rules", []string{http.MethodGet, http.MethodPost}},
		{"/os-security-group-default-rules/{id}", []string{http.MethodGet, http.MethodDelete}},
		{"/os-tenant-networks", []string{http.MethodPost}},
		{"/os-tenant-networks/{id}", []string{http.MethodDelete}},
		{"/servers/{serverID}/consoles", []string{http.MethodGet, http.MethodPost}},
		{"/servers/{serverID}/consoles/{id}", []string{http.MethodGet, http.MethodDelete}},
		{"/servers/{serverID}/os-virtual-interfaces", []string{http.MethodGet}},
	}
	for _, route := range routes {
		for _, method := range route.methods {
			router.Method(method, prefix+route.path, gone)
		}
	}
	router.Post(prefix+"/os-fixed-ips/{id}/action",
		h.withProject(h.removedResourceAction("reserve", "unreserve")))
	router.Post(prefix+"/os-networks/{id}/action", h.withProject(h.removedResourceAction(
		"disassociate", "disassociate_host", "disassociate_project", "associate_host",
	)))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L505-L560
func (h handler) showRemovedResource(w http.ResponseWriter, r *http.Request, _ requestScope) {
	if !acceptRequestBody(w, r) {
		return
	}
	if r.Method == http.MethodGet && refuseUndeclaredQuery(w, r) {
		return
	}
	writeFault(w, http.StatusGone, "computeFault", removedActionFault)
}

// acceptRequestBody applies Nova's checks of the content type and of a POST or
// PUT body, which precede the handler.
func acceptRequestBody(w http.ResponseWriter, r *http.Request) bool {
	data, ok := readRequestBody(w, r, "removed resource")
	if !ok {
		return false
	}
	if (r.Method == http.MethodPost || r.Method == http.MethodPut) && len(data) > 0 {
		if _, err := decodePython(data); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
			return false
		}
	}
	return true
}

// acceptMismatchedBody applies the body checks that Nova makes before it
// compares the project ID in the path with the token's.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L513-L572
func acceptMismatchedBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/action") {
		return acceptRequestBody(w, r)
	}
	data, ok := readRequestBody(w, r, "action")
	if !ok {
		return false
	}
	_, _, ok = peekAction(w, data)
	return ok
}

func (h handler) removedResourceAction(
	actions ...string,
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, _ requestScope) {
		data, ok := readRequestBody(w, r, "removed resource")
		if !ok {
			return
		}
		action, _, ok := peekAction(w, data)
		if !ok {
			return
		}
		if !slices.Contains(actions, action) {
			writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+action)
			return
		}
		writeFault(w, http.StatusGone, "computeFault", removedActionFault)
	}
}
