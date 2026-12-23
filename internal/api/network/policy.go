package network

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const resourceNotFound = "The resource could not be found."

type policyCaller struct {
	credentials app.Credentials
	global      bool
	unscoped    bool
}

func (h handler) policyCaller(r *http.Request) policyCaller {
	context, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
	if err != nil {
		return policyCaller{}
	}
	credentials := app.Credentials{
		UserID:          context.UserID,
		UserDomainID:    context.UserDomainID,
		ProjectID:       context.ProjectID,
		ProjectDomainID: context.ProjectDomainID,
		DomainID:        context.DomainID,
		System:          context.System,
		Roles:           make([]string, len(context.Roles)),
	}
	for i, role := range context.Roles {
		credentials.Roles[i] = role.Name
	}
	return policyCaller{
		credentials: credentials,
		global:      context.ProjectID != "" && app.HasGlobalAccess(credentials),
		unscoped:    context.ProjectID == "",
	}
}

func (c policyCaller) seesNetworkProjects() bool {
	return c.global || c.unscoped
}

func (c policyCaller) actingOnNetworkResource(projectID string, target policy.Target, found bool) string {
	if found && (c.global || target["network:project_id"] == projectID) {
		return app.TargetOwner(target)
	}
	return projectID
}

func (c policyCaller) acting(projectID string, target policy.Target, found bool) string {
	if found && c.global {
		return app.TargetOwner(target)
	}
	return projectID
}

func (c policyCaller) owner(projectID string, ownership requestOwnership) (string, bool) {
	if ownership.matches(projectID) {
		return projectID, true
	}
	requested := ownership.projectID
	if requested == nil {
		requested = ownership.tenantID
	}
	if !c.global || !ownership.matches(*requested) {
		return "", false
	}
	return *requested, true
}

func (c policyCaller) allowed(action string, target policy.Target) bool {
	return c.unscoped || app.Check(action, target, c.credentials)
}

func (c policyCaller) enforce(action string, attributes []app.PolicyAttribute, target policy.Target) error {
	if c.unscoped {
		return nil
	}
	return app.Enforce(action, attributes, target, c.credentials)
}

func (c policyCaller) authorizeCreate(
	w http.ResponseWriter, action string, attributes []app.PolicyAttribute, target policy.Target,
) bool {
	if err := c.enforce(action, attributes, target); err != nil {
		writePolicyRefusal(w, err)
		return false
	}
	return true
}

func (c policyCaller) authorizeShow(w http.ResponseWriter, action string, target policy.Target) bool {
	if !c.allowed(action, target) {
		writeResourceNotFound(w)
		return false
	}
	return true
}

func (c policyCaller) authorizeChange(
	w http.ResponseWriter, action, showAction string, attributes []app.PolicyAttribute, target policy.Target,
) bool {
	err := c.enforce(action, attributes, target)
	if err == nil {
		return true
	}
	if c.allowed(showAction, target) {
		writePolicyRefusal(w, err)
	} else {
		writeResourceNotFound(w)
	}
	return false
}

func (c policyCaller) authorizeMemberAction(
	w http.ResponseWriter, action, showAction string, target policy.Target,
) bool {
	if !c.authorizeShow(w, showAction, target) {
		return false
	}
	return c.authorizeCreate(w, action, nil, target)
}

func writePolicyRefusal(w http.ResponseWriter, err error) {
	writeError(w, http.StatusForbidden, "PolicyNotAuthorized", err.Error())
}

func writeResourceNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "HTTPNotFound", resourceNotFound)
}

func withTarget(target policy.Target, values policy.Target) policy.Target {
	merged := policy.Target{}
	for key, value := range target {
		merged[key] = value
	}
	for key, value := range values {
		merged[key] = value
	}
	return merged
}
