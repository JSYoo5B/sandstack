package network

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const maxCreateBody = 64 * 1024

func readCreateBody(w http.ResponseWriter, r *http.Request, resource string) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCreateBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeError(w, http.StatusRequestEntityTooLarge, "RequestEntityTooLarge", "The "+resource+" request is too large.")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "BadRequest", "Unable to read the "+resource+" request.")
		return nil, false
	}
	if contentType := r.Header.Get("Content-Type"); len(data) != 0 && contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "BadMediaType", "Expected an application/json request.")
			return nil, false
		}
	}
	return data, true
}

func (h handler) createNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "network")
	if !ok {
		return
	}
	params, err := parseCreateNetwork(data)
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) || writeRequestError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	caller := h.policyCaller(r)
	owner, ok := caller.owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Network ownership must match the authenticated project.")
		return
	}
	attributes := params.providerAttributes
	if params.external {
		attributes = append(attributes, app.PolicyAttribute{Name: externalField})
	}
	if params.shared {
		attributes = append(attributes, app.PolicyAttribute{Name: "shared"})
	}
	if params.mtu != 0 {
		attributes = append(attributes, app.PolicyAttribute{Name: mtuField})
	}
	if !params.portSecurity {
		attributes = append(attributes, app.PolicyAttribute{Name: "port_security_enabled"})
	}
	target := policy.Target{
		"project_id": owner, "tenant_id": owner, "shared": params.shared, "router:external": params.external,
		"port_security_enabled": params.portSecurity,
	}
	if h.service.WithinQuota("network", owner, 1) &&
		!caller.authorizeCreate(w, "create_network", attributes, target) {
		return
	}

	network, err := h.service.CreateNetworkWithRequest(owner, app.NetworkCreate{
		Name: params.name, Description: params.description, AdminDown: !params.adminStateUp,
		PortSecurityDisabled: !params.portSecurity, AvailabilityZoneHints: params.availabilityZoneHints,
		Shared: params.shared, External: params.external, Provider: params.provider, MTU: params.mtu,
	})
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	if errors.Is(err, app.ErrNetworkOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['network'].")
		return
	}
	if writeProviderSegmentError(w, err) || writeAvailabilityZoneError(w, err) || writeMTUError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to create the network.")
		return
	}
	body := h.describeNetwork(network, projectID, caller, target)
	body.IsDefault = new(bool)
	writeJSON(w, http.StatusCreated, networkResponse{Network: body})
}

func (h handler) updateNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "network")
	if !ok {
		return
	}
	changes, attributes, err := parseUpdateNetwork(data)
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) || writeRequestError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}

	networkID := pathParam(r, "networkID")
	caller := h.policyCaller(r)
	target, found := h.service.NetworkTarget(projectID, networkID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.Get(acting, networkID); err != nil {
		writeNetworkNotFound(w, networkID)
		return
	}
	if changes.PortSecurityEnabled != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: "port_security_enabled"})
	}
	if !caller.authorizeChange(w, "update_network", "get_network", attributes, target) {
		return
	}
	network, err := h.service.Update(acting, networkID, changes)
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if errors.Is(err, app.ErrNetworkForbidden) {
		writePolicyRefusal(w, &app.PolicyError{Rule: "rule:update_network"})
		return
	}
	if writeProviderSegmentError(w, err) || writeExternalNetworkError(w, err) || writeMTUError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to update the network.")
		return
	}
	writeJSON(w, http.StatusOK, networkResponse{Network: h.describeNetwork(network, projectID, caller, target)})
}

func (h handler) deleteNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	networkID := pathParam(r, "networkID")
	caller := h.policyCaller(r)
	target, found := h.service.NetworkTarget(projectID, networkID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.Get(acting, networkID); err != nil {
		writeNetworkNotFound(w, networkID)
		return
	}
	if !caller.authorizeChange(w, "delete_network", "get_network", nil, target) {
		return
	}
	err := h.service.Delete(acting, networkID)
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if errors.Is(err, app.ErrNetworkForbidden) {
		writePolicyRefusal(w, &app.PolicyError{Rule: "rule:delete_network"})
		return
	}
	var inUse *app.NetworkInUseError
	if errors.As(err, &inUse) {
		writeError(w, http.StatusConflict, "NetworkInUse", fmt.Sprintf(
			"Unable to complete operation on network %s. There are one or more ports still in use on the network, "+
				"id for these ports is: %s.", networkID, strings.Join(inUse.PortIDs, ",")))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to delete the network.")
		return
	}
	writeNoContent(w)
}
