package compute

import (
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	serverTopologyVersion = 78
	hostTopologyRule      = "compute:server:topology:host:index"
)

type serverTopologyBody struct {
	Nodes      []serverNodeBody `json:"nodes"`
	PageSizeKB *int             `json:"pagesize_kb"`
}

type serverNodeBody struct {
	CPUs     []int   `json:"vcpu_set"`
	Siblings [][]int `json:"siblings"`
	MemoryMB int     `json:"memory_mb"`

	*hostNodeBody
}

type hostNodeBody struct {
	HostNode int         `json:"host_node"`
	Pinning  map[int]int `json:"cpu_pinning"`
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
	topology, found := h.service.ServerTopology(scope.projectID, pathParam(r, "serverID"))
	if !found {
		writeServerNotFound(w, r)
		return
	}
	target := policy.Target{"project_id": scope.projectID}
	showHost := h.policy.Authorize(hostTopologyRule, scope.credentials, target) == nil
	body := serverTopologyBody{Nodes: []serverNodeBody{}, PageSizeKB: topology.PageSizeKiB}
	for _, node := range topology.Nodes {
		item := serverNodeBody{CPUs: node.CPUs, Siblings: [][]int{}, MemoryMB: node.MemoryMiB}
		if showHost {
			item.hostNodeBody = &hostNodeBody{HostNode: node.HostNode, Pinning: node.Pinning}
		}
		body.Nodes = append(body.Nodes, item)
	}
	writeJSON(w, http.StatusOK, body)
}
