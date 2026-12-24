package identity

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	roleAssignmentQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "group.id", schema: idStringSchema},
			{name: "role.id", schema: idStringSchema},
			{name: "scope.domain.id", schema: idStringSchema},
			{name: "scope.project.id", schema: idStringSchema},
			{name: "user.id", schema: schema{types: []string{"string"}}},
		},
	}

	roleAssignmentPolicyFilters = []string{
		"group.id", "role.id", "scope.domain.id", "scope.project.id", "scope.OS-INHERIT:inherited_to", "user.id",
		"scope.system",
	}
)

type roleAssignmentList struct {
	RoleAssignments []map[string]any `json:"role_assignments"`
	Links           projectListLinks `json:"links"`
}

func registerRoleAssignments(router chi.Router, h handler) {
	getAndHead(router, identityPath+"/role_assignments", h.listRoleAssignments)
}

func (h handler) listRoleAssignments(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := queryPairsOf(orderedQuery(r.URL.RawQuery))
	if detail, valid := validateRoleAssignmentQuery(query); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	request := roleAssignmentQuery(query)
	// The subtree policy has its project as target data.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/role_assignments.py#L98-L120
	if !request.IncludeSubtree && !h.acceptSubject(w, r, appidentity.SubjectUnlessDomainScoped) {
		return
	}
	listed, err := h.service.ListRoleAssignments(token, request)
	if err != nil {
		h.writeServiceError(w, r, err, request.PolicyAction(), "Unable to list role assignments.")
		return
	}
	body := roleAssignmentList{
		RoleAssignments: make([]map[string]any, 0, len(listed)),
		Links:           projectListLinks{Self: h.requestURL(r)},
	}
	for _, assignment := range listed {
		body.RoleAssignments = append(body.RoleAssignments, h.roleAssignmentBody(r, assignment))
	}
	writeJSON(w, r, http.StatusOK, body)
}

func validateRoleAssignmentQuery(query queryPairs) (string, bool) {
	if detail, valid := roleAssignmentQuerySchema.validate(query.object()); !valid {
		return detail, false
	}
	_, subtree := query.first("include_subtree")
	if _, project := query.first("scope.project.id"); subtree && !project {
		return "'scope.project.id' is a dependency of 'include_subtree'", false
	}
	_, user := query.first("user.id")
	if _, group := query.first("group.id"); user && group {
		return pythonMultiDictRepr(query) + " is valid under each of {'required': ['group.id']}, " +
			"{'required': ['user.id']}", false
	}
	return "", true
}

func pythonMultiDictRepr(query queryPairs) string {
	items := make([]string, 0, len(query))
	for _, pair := range query {
		items = append(items, "("+pythonStringRepr(pair.key)+", "+pythonStringRepr(pair.value)+")")
	}
	return "ImmutableMultiDict([" + strings.Join(items, ", ") + "])"
}

func queryFilterIsTrue(query queryPairs, name string) bool {
	value, found := query.first(name)
	return found && value != "0"
}

func roleAssignmentQuery(query queryPairs) appidentity.RoleAssignmentQuery {
	first := func(name string) string {
		value, _ := query.first(name)
		return value
	}
	request := appidentity.RoleAssignmentQuery{
		RoleID:         first("role.id"),
		UserID:         first("user.id"),
		GroupID:        first("group.id"),
		DomainID:       first("scope.domain.id"),
		ProjectID:      first("scope.project.id"),
		System:         first("scope.system"),
		Effective:      queryFilterIsTrue(query, "effective"),
		IncludeNames:   queryFilterIsTrue(query, "include_names"),
		IncludeSubtree: queryFilterIsTrue(query, "include_subtree"),
		Filters:        map[string]string{},
	}
	if value, found := query.first("scope.OS-INHERIT:inherited_to"); found {
		inherited := value == "projects"
		request.Inherited = &inherited
	}
	for _, name := range roleAssignmentPolicyFilters {
		if value, found := query.first(name); found {
			request.Filters[name] = value
		}
	}
	return request
}

func (h handler) roleAssignmentBody(r *http.Request, assignment appidentity.ListedRoleAssignment) map[string]any {
	names := assignment.Names
	link := ""
	inherited := assignment.Inherited
	links := map[string]any{}
	scope := map[string]any{}
	body := map[string]any{"links": links, "scope": scope}

	switch assignment.TargetKind {
	case domainidentity.TargetProject:
		project := map[string]any{"id": assignment.TargetID}
		if names != nil {
			project["name"] = names.Target.Name
			project["domain"] = map[string]any{"id": names.Target.DomainID, "name": names.Target.DomainName}
		}
		scope["project"] = project
		switch {
		case assignment.Indirect.DomainID != "":
			inherited, link = true, "/domains/"+assignment.Indirect.DomainID
		case assignment.Indirect.ProjectID != "":
			inherited, link = true, "/projects/"+assignment.Indirect.ProjectID
		default:
			link = "/projects/" + assignment.TargetID
		}
	case domainidentity.TargetDomain:
		target := map[string]any{"id": assignment.TargetID}
		if names != nil {
			target["name"] = names.Target.Name
		}
		scope["domain"] = target
		link = "/domains/" + assignment.TargetID
	case domainidentity.TargetSystem:
		scope["system"] = map[string]any{"all": true}
		link = "/system"
	}

	actor := map[string]any{"id": assignment.ActorID}
	if names != nil {
		actor["name"] = names.Actor.Name
		actor["domain"] = map[string]any{"id": names.Actor.DomainID, "name": names.Actor.DomainName}
	}
	switch {
	case assignment.ActorKind == domainidentity.ActorGroup:
		body["group"] = actor
		link += "/groups/" + assignment.ActorID
	case assignment.Indirect.GroupID != "":
		body["user"] = actor
		links["membership"] = h.endpointURL(r,
			identityPath+"/groups/"+assignment.Indirect.GroupID+"/users/"+assignment.ActorID)
		link += "/groups/" + assignment.Indirect.GroupID
	default:
		body["user"] = actor
		link += "/users/" + assignment.ActorID
	}

	role := map[string]any{"id": assignment.RoleID}
	if names != nil {
		role["name"] = names.Role.Name
		if names.Role.DomainID != "" {
			role["domain"] = map[string]any{"id": names.Role.DomainID, "name": names.Role.DomainName}
		}
	}
	body["role"] = role
	priorRole := ""
	if assignment.Indirect.RoleID != "" {
		link += "/roles/" + assignment.Indirect.RoleID
		priorRole = "/prior_role/" + assignment.RoleID + "/implies/" + assignment.Indirect.RoleID
	} else {
		link += "/roles/" + assignment.RoleID
	}

	if inherited {
		scope["OS-INHERIT:inherited_to"] = "projects"
		link = "/OS-INHERIT" + link + "/inherited_to_projects"
	}
	links["assignment"] = h.endpointURL(r, identityPath+link)
	if priorRole != "" {
		links["prior_role"] = h.endpointURL(r, identityPath+priorRole)
	}
	return body
}
