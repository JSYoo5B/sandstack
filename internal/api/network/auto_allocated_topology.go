package network

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	autoAllocationDryRun     = "dry-run"
	autoAllocationCollection = "auto_allocated_topologies"
)

type autoAllocatedTopologyBody struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
}

type autoAllocatedTopologyResponse struct {
	Topology autoAllocatedTopologyBody `json:"auto_allocated_topology"`
}

func (h handler) registerAutoAllocatedTopology(router chi.Router) {
	path := Path + "/auto-allocated-topology/{projectID}"
	router.Get(path, h.withProject(h.showAutoAllocatedTopology))
	router.Delete(path, h.withProject(h.deleteAutoAllocatedTopology))
}

// autoAllocationTarget resolves the project of the request path. The literal
// None stands for the caller's project.
func (h handler) autoAllocationTarget(
	w http.ResponseWriter, r *http.Request, projectID string,
) (policyCaller, app.Caller, string, bool) {
	caller := h.policyCaller(r)
	target := pathParam(r, "projectID")
	if target == "None" {
		target = projectID
	}
	if !caller.admin() && target != projectID {
		writeError(w, http.StatusForbidden, "NotAuthorized", "Not authorized.")
		return policyCaller{}, app.Caller{}, "", false
	}
	return caller, app.Caller{ProjectID: projectID, Admin: caller.global}, target, true
}

func (h handler) showAutoAllocatedTopology(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The auto allocated topology query is malformed.")
		return
	}
	w, match, ok := refuseRevisionMatch(w, r, autoAllocationCollection)
	if !ok {
		return
	}
	caller, acting, target, ok := h.autoAllocationTarget(w, r, projectID)
	if !ok {
		return
	}
	fields := query["fields"]
	var id string
	switch {
	case slices.Contains(fields, autoAllocationDryRun):
		id = "dry-run=pass"
		err = h.service.CheckAutoAllocationRequirements(acting)
	case len(fields) > 0:
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad auto_allocate request: Unrecognized field.")
		return
	default:
		if target == app.NoProject {
			h.refuseTopologyWithoutProject(w, acting)
			return
		}
		id, err = h.service.AutoAllocatedTopology(acting, target, match)
	}
	if err != nil {
		writeAutoAllocationError(w, err)
		return
	}
	if !caller.authorizeShow(w, "get_auto_allocated_topology", policy.Target{"project_id": target}) {
		return
	}
	writeJSON(w, http.StatusOK, autoAllocatedTopologyResponse{
		Topology: autoAllocatedTopologyBody{ID: id, ProjectID: target},
	})
}

func (h handler) deleteAutoAllocatedTopology(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, match, ok := refuseRevisionMatch(w, r, autoAllocationCollection)
	if !ok {
		return
	}
	caller, acting, target, ok := h.autoAllocationTarget(w, r, projectID)
	if !ok {
		return
	}
	if target == app.NoProject {
		h.refuseTopologyWithoutProject(w, acting)
		return
	}
	// Neutron reads the topology, which builds a missing one, before it
	// authorizes the delete.
	if _, err := h.service.AutoAllocatedTopology(acting, target, match); err != nil {
		writeAutoAllocationError(w, err)
		return
	}
	if !caller.authorizeChange(w, "delete_auto_allocated_topology", "get_auto_allocated_topology", nil,
		policy.Target{"project_id": target}) {
		return
	}
	if err := h.service.DeleteAutoAllocatedTopology(target, match); err != nil {
		writeAutoAllocationError(w, err)
		return
	}
	writeNoContent(w)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/auto_allocate/db.py#L206-L217
func (h handler) refuseTopologyWithoutProject(w http.ResponseWriter, acting app.Caller) {
	if err := h.service.CheckAutoAllocationRequirements(acting); err != nil {
		writeAutoAllocationError(w, err)
		return
	}
	writeResourceNotFound(w)
}

func writeAutoAllocationError(w http.ResponseWriter, err error) {
	var failure *app.AutoAllocationError
	var inUse *app.NetworkInUseError
	switch {
	case errors.As(err, &failure):
		writeError(w, http.StatusConflict, "AutoAllocationFailure", failure.Error())
	case errors.As(err, &inUse):
		writeError(w, http.StatusConflict, "NetworkInUse", fmt.Sprintf(
			"Unable to complete operation on network %s. There are one or more ports still in use on the network, "+
				"id for these ports is: %s.", inUse.NetworkID, strings.Join(inUse.PortIDs, ",")))
	case errors.Is(err, app.ErrSubnetPoolQuotaExceeded):
		writeError(w, http.StatusConflict, "SubnetPoolQuotaExceeded", "Per-project subnet pool prefix quota exceeded.")
	case errors.Is(err, app.ErrRouterInUse):
		writeError(w, http.StatusConflict, "RouterInUse", err.Error())
	case errors.Is(err, app.ErrRouterInterfaceInUseByFloatingIP):
		writeError(w, http.StatusConflict, "RouterInterfaceInUseByFloatingIP", err.Error())
	case errors.Is(err, app.ErrRouterInterfaceInUseByRoute):
		writeError(w, http.StatusConflict, "RouterInterfaceInUseByRoute", err.Error())
	case errors.Is(err, app.ErrRouterGatewayInUseByFloatingIP):
		writeError(w, http.StatusConflict, "RouterExternalGatewayInUseByFloatingIp", err.Error())
	case writeIPAMError(w, err):
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Unable to process the auto allocated topology request.")
	}
}
