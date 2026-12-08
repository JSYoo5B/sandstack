package network

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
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
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	if !params.matches(projectID) {
		writeError(w, http.StatusBadRequest, "BadRequest", "Network ownership must match the authenticated project.")
		return
	}
	if params.shared {
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "Shared network creation requires administrator privileges.")
		return
	}

	network, err := h.service.CreateNetworkWithRequest(projectID, app.NetworkCreate{
		Name: params.name, Description: params.description, AdminDown: !params.adminStateUp,
		PortSecurityDisabled: !params.portSecurity, AvailabilityZoneHints: params.availabilityZoneHints,
	})
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	if errors.Is(err, app.ErrNetworkOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['network'].")
		return
	}
	if writeAvailabilityZoneError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to create the network.")
		return
	}
	body := h.describeNetwork(network, projectID)
	body.IsDefault = new(bool)
	writeJSON(w, http.StatusCreated, networkResponse{Network: body})
}

func (h handler) updateNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "network")
	if !ok {
		return
	}
	changes, err := parseUpdateNetwork(data)
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}

	networkID := pathParam(r, "networkID")
	network, err := h.service.Update(projectID, networkID, changes)
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if errors.Is(err, app.ErrNetworkForbidden) {
		writeNetworkForbidden(w, "update")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to update the network.")
		return
	}
	writeJSON(w, http.StatusOK, networkResponse{Network: h.describeNetwork(network, projectID)})
}

func (h handler) deleteNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	networkID := pathParam(r, "networkID")
	err := h.service.Delete(projectID, networkID)
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if errors.Is(err, app.ErrNetworkForbidden) {
		writeNetworkForbidden(w, "delete")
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
