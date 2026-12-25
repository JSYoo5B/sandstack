package compute

import (
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func policyCredentials(context appidentity.TokenContext) appcompute.Credentials {
	credentials := appcompute.Credentials{
		UserID:    context.UserID,
		ProjectID: context.ProjectID,
		DomainID:  context.DomainID,
		System:    context.System,
		Roles:     make([]string, len(context.Roles)),
	}
	for i, role := range context.Roles {
		credentials.Roles[i] = role.Name
	}
	return credentials
}

func (h handler) authorize(w http.ResponseWriter, scope requestScope, action string, target policy.Target) bool {
	if err := h.policy.Authorize(action, scope.credentials, target); err != nil {
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
		return false
	}
	return true
}

func (h handler) authorizeProject(w http.ResponseWriter, scope requestScope, action string) bool {
	return h.authorize(w, scope, action, policy.Target{"project_id": scope.projectID})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L342-L358
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1397-L1402
func (h handler) authorizeServer(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string,
) (requestScope, bool) {
	owner, found := h.service.Owner(pathParam(r, "serverID"))
	return h.authorizeServerOwner(w, scope, owner, found, action)
}

// authorizeServerOwner hides a server from other projects as Nova's instance
// query does. A build request is read without looking at the caller's project.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3143-L3188
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/build_request.py#L172-L185
func (h handler) authorizeServerOwner(
	w http.ResponseWriter, scope requestScope, owner appcompute.ServerOwner, found bool, action string,
) (requestScope, bool) {
	hidden := !scope.admin && !owner.Unscheduled
	if found && scope.projectID == "" && hidden {
		writeFault(w, http.StatusForbidden, "forbidden", "Forbidden")
		return scope, false
	}
	if !found || (owner.ProjectID != scope.projectID && hidden) {
		return scope, true
	}
	if !h.authorize(w, scope, action, policy.Target{"project_id": owner.ProjectID, "user_id": owner.UserID}) {
		return scope, false
	}
	return scope.onProject(owner.ProjectID), true
}

func (h handler) authorizeServerGroup(
	w http.ResponseWriter, scope requestScope, groupID, action string,
) (requestScope, bool) {
	projectID, found := h.serverGroups.Owner(groupID)
	if !found || (projectID != scope.projectID && !scope.admin) {
		return scope, true
	}
	if !h.authorize(w, scope, action, policy.Target{"project_id": projectID}) {
		return scope, false
	}
	return scope.onProject(projectID), true
}

func (s requestScope) onProject(projectID string) requestScope {
	if projectID != s.projectID {
		s.actorProjectID = s.projectID
		s.projectID = projectID
	}
	return s
}
