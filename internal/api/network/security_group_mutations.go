package network

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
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
	caller := h.policyCaller(r)
	owner, ok := caller.owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Security group ownership must match the authenticated project.")
		return
	}
	if h.service.WithinQuota("security_group", owner, 1) &&
		!caller.authorizeCreate(w, "create_security_group", nil, policy.Target{"project_id": owner, "tenant_id": owner}) {
		return
	}
	group, err := h.service.CreateSecurityGroup(owner, params.name, params.description, params.stateful)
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
	acting, ok := h.authorizeSecurityGroupChange(w, r, projectID, "update_security_group")
	if !ok {
		return
	}
	group, err := h.service.UpdateSecurityGroup(acting, pathParam(r, "groupID"), changes)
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

	acting, ok := h.authorizeSecurityGroupChange(w, r, projectID, "delete_security_group")
	if !ok {
		return
	}
	err := h.service.DeleteSecurityGroup(acting, pathParam(r, "groupID"))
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

func (h handler) authorizeSecurityGroupChange(
	w http.ResponseWriter, r *http.Request, projectID, action string,
) (string, bool) {
	groupID := pathParam(r, "groupID")
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupTarget(projectID, groupID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetSecurityGroup(acting, groupID); err != nil {
		if errors.Is(err, app.ErrSecurityGroupNotFound) {
			writeSecurityGroupNotFound(w, groupID)
		} else {
			writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to read the security group.")
		}
		return "", false
	}
	if !caller.authorizeChange(w, action, "get_security_group", nil, target) {
		return "", false
	}
	return acting, true
}

func writeSecurityGroupRequestError(w http.ResponseWriter, err error) {
	if writeDescriptionError(w, err) {
		return
	}
	writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
}
