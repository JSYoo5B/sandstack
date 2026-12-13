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

func (h handler) authorizeServer(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string,
) (requestScope, bool) {
	owner, found := h.service.Owner(pathParam(r, "serverID"))
	if !found || (owner.ProjectID != scope.projectID && !h.policy.IsAdmin(scope.credentials)) {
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
	if !found || (projectID != scope.projectID && !h.policy.IsAdmin(scope.credentials)) {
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
