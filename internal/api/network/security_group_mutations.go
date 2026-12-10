package network

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func (h handler) createSecurityGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "security group")
	if !ok {
		return
	}
	params, err := parseCreateSecurityGroup(data)
	if err != nil {
		writeSecurityGroupRequestError(w, err)
		return
	}
	if !params.matches(projectID) {
		writeError(w, http.StatusBadRequest, "BadRequest", "Security group ownership must match the authenticated project.")
		return
	}
	group, err := h.service.CreateSecurityGroup(projectID, params.name, params.description, params.stateful)
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	switch {
	case errors.Is(err, app.ErrSecurityGroupDefaultName):
		writeError(w, http.StatusConflict, "SecurityGroupDefaultAlreadyExists", "The default security group already exists.")
	case errors.Is(err, app.ErrSecurityGroupOverQuota):
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['security_group'].")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to create the security group.")
	default:
		writeJSON(w, http.StatusCreated, securityGroupResponse{Group: h.describeSecurityGroup(projectID, group)})
	}
}

func (h handler) updateSecurityGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "security group")
	if !ok {
		return
	}
	changes, err := parseUpdateSecurityGroup(data)
	if err != nil {
		writeSecurityGroupRequestError(w, err)
		return
	}
	group, err := h.service.UpdateSecurityGroup(projectID, pathParam(r, "groupID"), changes)
	switch {
	case errors.Is(err, app.ErrSecurityGroupForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "rule:update_security_group is disallowed by policy")
	case errors.Is(err, app.ErrSecurityGroupDefaultName):
		writeError(w, http.StatusConflict, "SecurityGroupDefaultAlreadyExists", "Default security group already exists.")
	case errors.Is(err, app.ErrSecurityGroupNotFound):
		writeSecurityGroupNotFound(w, pathParam(r, "groupID"))
	case errors.Is(err, app.ErrSecurityGroupInUse):
		writeError(w, http.StatusConflict, "SecurityGroupInUse", "The security group is bound to a port.")
	case errors.Is(err, app.ErrSecurityGroupDefaultUpdate):
		writeError(w, http.StatusConflict, "SecurityGroupCannotUpdateDefault", "Updating default security group not allowed.")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to update the security group.")
	default:
		writeJSON(w, http.StatusOK, securityGroupResponse{Group: h.describeSecurityGroup(projectID, group)})
	}
}

func (h handler) deleteSecurityGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	err := h.service.DeleteSecurityGroup(projectID, pathParam(r, "groupID"))
	switch {
	case errors.Is(err, app.ErrSecurityGroupForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "rule:delete_security_group is disallowed by policy")
	case errors.Is(err, app.ErrSecurityGroupNotFound):
		writeSecurityGroupNotFound(w, pathParam(r, "groupID"))
	case errors.Is(err, app.ErrSecurityGroupDefaultDelete):
		writeError(w, http.StatusConflict, "SecurityGroupCannotRemoveDefault", "Insufficient rights for removing default security group.")
	case errors.Is(err, app.ErrSecurityGroupInUse):
		writeError(w, http.StatusConflict, "SecurityGroupInUse", "The security group is bound to a port.")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to delete the security group.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeSecurityGroupRequestError(w http.ResponseWriter, err error) {
	if writeDescriptionError(w, err) {
		return
	}
	writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
}
