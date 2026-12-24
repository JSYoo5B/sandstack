package compute

import "net/http"

const serverTopologyVersion = 78

type serverTopologyBody struct {
	Nodes      []any `json:"nodes"`
	PageSizeKB *int  `json:"pagesize_kb"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_topology.py#L29-L82
func (h handler) showServerTopology(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !scope.version.atLeast(serverTopologyVersion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "compute:server:topology:index")
	if !allowed {
		return
	}
	owner, found := h.service.Owner(pathParam(r, "serverID"))
	if !found || owner.ProjectID != scope.projectID {
		writeServerNotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, serverTopologyBody{Nodes: []any{}})
}
