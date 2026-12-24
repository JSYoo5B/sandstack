package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type routerInterfaceBody struct {
	ID        string   `json:"id"`
	PortID    string   `json:"port_id"`
	NetworkID string   `json:"network_id"`
	SubnetID  string   `json:"subnet_id"`
	SubnetIDs []string `json:"subnet_ids"`
	ProjectID string   `json:"project_id"`
}

type routerInterfaceAction int

const (
	addRouterInterface routerInterfaceAction = iota
	removeRouterInterface
)

func (h handler) changeRouterInterface(action routerInterfaceAction) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "router interface")
		if !ok {
			return
		}
		fields, shape := readActionBody(data, "router")
		if shape == actionBodyMalformed {
			writeError(w, http.StatusBadRequest, "BadRequest", "the router interface request must be one JSON object")
			return
		}
		w, ifMatch, ok := constrainRevision(w, r)
		if !ok {
			return
		}
		routerID := pathParam(r, "routerID")
		policyAction := "add_router_interface"
		if action == removeRouterInterface {
			policyAction = "remove_router_interface"
		}
		projectID, ok = h.authorizeRouterAction(w, r, projectID, routerID, policyAction)
		if !ok {
			return
		}
		if shape == actionBodyUnreadable || shape == actionBodyAbsent && action == removeRouterInterface {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		portID, subnetID, err := parseRouterInterface(fields, action)
		if err != nil {
			writeError(w, http.StatusBadRequest, "BadRequest", "Bad router request: "+err.Error()+".")
			return
		}
		var port domain.Port
		switch {
		case action == addRouterInterface && portID != "":
			port, err = h.service.AddRouterInterfaceByPortAs(h.policyCaller(r).appCaller(), projectID, routerID, portID, ifMatch)
		case action == addRouterInterface:
			port, err = h.service.AddRouterInterfaceAs(h.policyCaller(r).appCaller(), projectID, routerID, subnetID, ifMatch)
		case portID != "":
			port, err = h.service.RemoveRouterInterfaceByPort(projectID, routerID, portID, subnetID, ifMatch)
		default:
			port, err = h.service.RemoveRouterInterfaceAs(h.policyCaller(r).appCaller(), projectID, routerID, subnetID, ifMatch)
		}
		if err != nil {
			writeRouterInterfaceError(w, routerID, portID, subnetID, err)
			return
		}
		var subnetIDs []string
		for _, fixedIP := range port.FixedIPs() {
			subnetIDs = append(subnetIDs, fixedIP.SubnetID)
		}
		primary := subnetIDs[0]
		if action == addRouterInterface {
			primary = subnetIDs[len(subnetIDs)-1]
		}
		writeJSON(w, http.StatusOK, routerInterfaceBody{
			ID:        routerID,
			PortID:    port.ID,
			NetworkID: port.NetworkID,
			SubnetID:  primary,
			SubnetIDs: subnetIDs,
			ProjectID: port.ProjectID,
		})
	}
}

func parseRouterInterface(
	fields map[string]json.RawMessage, action routerInterfaceAction,
) (portID, subnetID string, err error) {
	_, hasPort := fields["port_id"]
	_, hasSubnet := fields["subnet_id"]
	if !hasPort && !hasSubnet {
		return "", "", errors.New("Either subnet_id or port_id must be specified")
	}
	ids := map[string]string{}
	for _, field := range []string{"port_id", "subnet_id"} {
		value, ok := fields[field]
		if !ok {
			continue
		}
		var id string
		if !decodeCreateField(value, &id) || !resourceUUIDPattern.MatchString(id) {
			return "", "", errors.New("'" + pythonText(value) + "' is not a valid UUID")
		}
		ids[field] = strings.ToLower(id)
	}
	if action == addRouterInterface && hasPort && hasSubnet {
		return "", "", errors.New("Cannot specify both subnet-id and port-id")
	}
	return ids["port_id"], ids["subnet_id"], nil
}

func writeRouterInterfaceError(w http.ResponseWriter, routerID, portID, subnetID string, err error) {
	if writeTrunkRefusal(w, err) || writeIPAMError(w, err) {
		return
	}
	var foreignSubnet *app.FixedIPSubnetError
	if errors.As(err, &foreignSubnet) {
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+err.Error()+".")
		return
	}
	var hidden *app.FixedIPSubnetNotFoundError
	if errors.As(err, &hidden) {
		subnetID = hidden.SubnetID
	}
	switch {
	case errors.Is(err, app.ErrRouterNotFound):
		writeRouterError(w, routerID, err)
	case errors.Is(err, app.ErrSubnetNotFound):
		writeSubnetError(w, subnetID, err)
	case errors.Is(err, app.ErrPortNotFound):
		writePortError(w, portID, err)
	case errors.Is(err, app.ErrRouterInterfacePortNotFound):
		writeError(w, http.StatusNotFound, "RouterInterfaceNotFound",
			fmt.Sprintf("Router %s does not have an interface with id %s", routerID, portID))
	case errors.Is(err, app.ErrRouterInterfaceNotFound):
		writeError(w, http.StatusNotFound, "RouterInterfaceNotFoundForSubnet",
			fmt.Sprintf("Router %s has no interface on subnet %s", routerID, subnetID))
	case errors.Is(err, app.ErrRouterSubnetAttached), errors.Is(err, app.ErrRouterSubnetOverlap),
		errors.Is(err, app.ErrRouterPortNoFixedIP), errors.Is(err, app.ErrRouterSubnetNoGateway),
		errors.Is(err, app.ErrRouterSubnetNotOwned), errors.Is(err, app.ErrRouterSubnetExternalRA),
		errors.Is(err, app.ErrRouterPortOutsidePool):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	case errors.Is(err, app.ErrRouterPortMultipleIPv4):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad router request: "+err.Error()+".")
	case errors.Is(err, app.ErrPortInvalidIPForSubnet):
		writePortAddressError(w, err)
	case errors.Is(err, app.ErrPortIPAlreadyAllocated):
		writeError(w, http.StatusConflict, "IpAddressAlreadyAllocated", err.Error())
	case errors.Is(err, app.ErrRouterInterfaceSubnetMismatch):
		writeError(w, http.StatusBadRequest, "SubnetMismatchForPort", err.Error())
	case errors.Is(err, app.ErrRouterInterfaceInUseByFloatingIP):
		writeError(w, http.StatusConflict, "RouterInterfaceInUseByFloatingIP", err.Error())
	case errors.Is(err, app.ErrRouterInterfaceInUseByRoute):
		writeError(w, http.StatusConflict, "RouterInterfaceInUseByRoute", err.Error())
	case errors.Is(err, app.ErrPortInUse):
		writeError(w, http.StatusConflict, "PortInUse", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the router interface request.")
	}
}
