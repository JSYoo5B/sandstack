package network

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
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
	return data, true
}

func (h handler) createNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "network")
	if !ok {
		return
	}
	if bodies, bulk, fault := splitBulkCreate(data, "networks", "network"); bulk {
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		h.createNetworks(w, r, projectID, bodies)
		return
	}
	plan, ok := h.planNetworkCreate(w, r, projectID, data)
	if !ok || !h.authorizeNetworkCreate(w, r, plan) {
		return
	}
	network, err := h.service.CreateNetworkWithRequest(plan.owner, plan.request())
	if err != nil {
		writeNetworkCreateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, networkResponse{Network: h.createdNetworkBody(r, projectID, plan, network)})
}

type networkCreatePlan struct {
	params createNetworkParams
	owner  string
	qos    *app.QoSAttachment
}

func (p networkCreatePlan) request() app.NetworkCreate {
	params := p.params
	return app.NetworkCreate{
		Name: params.name, Description: params.description, AdminDown: !params.adminStateUp,
		PortSecurityDisabled: !params.portSecurity, AvailabilityZoneHints: params.availabilityZoneHints,
		Shared: params.shared, External: params.external, IsDefault: params.isDefault, Provider: params.provider, MTU: params.mtu,
		QoS: p.qos, VLANTransparent: params.vlanTransparent, QinQ: params.qinq,
	}
}

func (p networkCreatePlan) target() policy.Target {
	return policy.Target{
		"project_id": p.owner, "tenant_id": p.owner, "shared": p.params.shared,
		"router:external": p.params.external, "is_default": p.params.isDefault,
		"port_security_enabled": p.params.portSecurity,
	}
}

func (h handler) planNetworkCreate(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte,
) (networkCreatePlan, bool) {
	if !h.checkCoreRequest(w, r, projectID, data, "network", networkAttributeSpecs, true) {
		return networkCreatePlan{}, false
	}
	params, err := parseCreateNetwork(data)
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) || writeRequestError(w, err) {
		return networkCreatePlan{}, false
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return networkCreatePlan{}, false
	}
	owner, ok := h.policyCaller(r).owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Network ownership must match the authenticated project.")
		return networkCreatePlan{}, false
	}
	qos := h.policyCaller(r).qosAttachment(projectID, params.qosPolicyID)
	return networkCreatePlan{params: params, owner: owner, qos: qos}, true
}

func (h handler) authorizeNetworkCreate(w http.ResponseWriter, r *http.Request, plan networkCreatePlan) bool {
	params := plan.params
	attributes := params.providerAttributes
	if params.external {
		attributes = append(attributes, app.PolicyAttribute{Name: externalField})
	}
	if params.isDefault {
		attributes = append(attributes, app.PolicyAttribute{Name: isDefaultField})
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
	if params.qosPolicyID != nil && *params.qosPolicyID != "" {
		attributes = append(attributes, app.PolicyAttribute{Name: qosPolicyIDField})
	}
	caller := h.policyCaller(r)
	return !h.service.WithinQuota("network", plan.owner) ||
		caller.authorizeCreate(w, "create_network", attributes, plan.target())
}

func writeNetworkCreateError(w http.ResponseWriter, err error) {
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	if errors.Is(err, app.ErrNetworkOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['network'].")
		return
	}
	if writeProviderSegmentError(w, err) || writeAvailabilityZoneError(w, err) || writeMTUError(w, err) ||
		writeQoSAttachmentError(w, err) || writeDefaultExternalNetworkError(w, err) ||
		writeVLANAttributeError(w, err) {
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to create the network.")
}

func (h handler) createdNetworkBody(
	r *http.Request, projectID string, plan networkCreatePlan, network domain.Network,
) networkBody {
	body := h.describeNetwork(network, projectID, h.policyCaller(r), plan.target())
	body.IsDefault = &plan.params.isDefault
	return body
}

func (h handler) updateNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "network")
	if !ok {
		return
	}
	if !h.checkCoreRequest(w, r, projectID, data, "network", networkAttributeSpecs, false) {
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

	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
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
	if changes.Shared != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: "shared"})
	}
	if !caller.authorizeChange(w, "update_network", "get_network", attributes, target) {
		return
	}
	if changes.QoS != nil {
		changes.QoS = caller.qosAttachment(projectID, &changes.QoS.PolicyID)
	}
	if !caller.global {
		changes.SubnetScope = projectID
	}
	network, err := h.service.Update(acting, networkID, changes, ifMatch)
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if errors.Is(err, app.ErrNetworkForbidden) {
		writePolicyRefusal(w, &app.PolicyError{Rule: "rule:update_network"})
		return
	}
	var sharing *app.NetworkSharingInUseError
	if errors.As(err, &sharing) {
		writeError(w, http.StatusConflict, "InvalidSharedSetting", sharing.Error())
		return
	}
	if writeProviderSegmentError(w, err) || writeExternalNetworkError(w, err) || writeMTUError(w, err) ||
		writeQoSAttachmentError(w, err) || writeDefaultExternalNetworkError(w, err) {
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

	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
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
	err := h.service.DeleteAs(app.Caller{ProjectID: acting, Admin: caller.global}, acting, networkID, ifMatch)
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
	if writeTrunkRefusal(w, err) {
		return
	}
	var floatingIP *app.NetworkFloatingIPNotFoundError
	if errors.As(err, &floatingIP) {
		writeError(w, http.StatusNotFound, "FloatingIPNotFound",
			fmt.Sprintf("Floating IP %s could not be found", floatingIP.FloatingIPID))
		return
	}
	if errors.Is(err, app.ErrNetworkForeignSubnets) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to delete the network.")
		return
	}
	writeNoContent(w)
}
