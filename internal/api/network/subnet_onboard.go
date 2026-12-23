package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// The response is a bare list, and the body reaches the plugin unvalidated.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1474-L1518
func (h handler) onboardNetworkSubnets(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "subnetpool")
	if !ok {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	poolID := pathParam(r, "subnetPoolID")
	caller := h.policyCaller(r)
	target, found := h.service.SubnetPoolTarget(poolID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetSubnetPool(acting, poolID); err != nil {
		writeSubnetPoolError(w, poolID, err)
		return
	}
	if !caller.authorizeMemberAction(w, "onboard_network_subnets", "get_subnetpool", target) {
		return
	}
	body, err := readObject(data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	value, found := body["network_id"]
	if !found || isNull(value) {
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: network_id must be specified.")
		return
	}
	subnets, err := h.service.OnboardNetworkSubnets(
		acting, caller.appCaller(), poolID, pythonText(json.RawMessage(value)), ifMatch)
	if err != nil {
		writeSubnetOnboardError(w, poolID, err)
		return
	}
	type onboardedSubnet struct {
		ID   string `json:"id"`
		CIDR string `json:"cidr"`
	}
	response := make([]onboardedSubnet, len(subnets))
	for i, subnet := range subnets {
		response[i] = onboardedSubnet{ID: subnet.ID, CIDR: subnet.CIDR.String()}
	}
	writeJSON(w, http.StatusOK, response)
}

func writeSubnetOnboardError(w http.ResponseWriter, poolID string, err error) {
	var missing *app.NetworkNotFoundError
	var conflict *app.SubnetOnboardConflictError
	switch {
	case errors.As(err, &missing):
		writeError(w, http.StatusNotFound, "NetworkNotFound",
			fmt.Sprintf("Network %s could not be found.", missing.ID))
	case errors.Is(err, app.ErrSubnetOnboardNotOwner):
		writeError(w, http.StatusForbidden, "NotAuthorized", "Not authorized.")
	case errors.As(err, &conflict):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolUpdate",
			fmt.Sprintf("Illegal subnetpool update : %s.", conflict))
	default:
		writeSubnetPoolError(w, poolID, err)
	}
}
