package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const endpointFilterPath = identityPath + "/OS-EP-FILTER"

func registerEndpointFilter(router chi.Router, h handler) {
	projectEndpointsPath := endpointFilterPath + "/projects/{projectID}/endpoints"
	projectEndpointPath := projectEndpointsPath + "/{endpointID}"
	getAndHead(router, projectEndpointsPath, h.listProjectEndpoints)
	getAndHead(router, projectEndpointPath, h.checkProjectEndpoint)
	router.Put(projectEndpointPath, h.addProjectEndpoint)
	router.Delete(projectEndpointPath, h.removeProjectEndpoint)
	getAndHead(router, endpointFilterPath+"/endpoints/{endpointID}/projects", h.listEndpointProjects)

	groupsPath := endpointFilterPath + "/endpoint_groups"
	groupPath := groupsPath + "/{groupID}"
	getAndHead(router, groupsPath, h.listEndpointGroups)
	router.Post(groupsPath, h.createEndpointGroup)
	getAndHead(router, groupPath, h.getEndpointGroup)
	router.Patch(groupPath, h.updateEndpointGroup)
	router.Delete(groupPath, h.deleteEndpointGroup)
	getAndHead(router, groupPath+"/endpoints", h.listEndpointGroupEndpoints)
	getAndHead(router, groupPath+"/projects", h.listEndpointGroupProjects)
	getAndHead(router, groupPath+"/projects/{projectID}", h.getProjectEndpointGroup)
	router.Put(groupPath+"/projects/{projectID}", h.addProjectEndpointGroup)
	router.Delete(groupPath+"/projects/{projectID}", h.removeProjectEndpointGroup)
	getAndHead(router, endpointFilterPath+"/projects/{projectID}/endpoint_groups", h.listProjectEndpointGroups)
}

func (h handler) listProjectEndpoints(w http.ResponseWriter, r *http.Request) {
	endpoints, err := h.service.ListProjectEndpoints(authToken(r), pathParam(r, "projectID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoints_for_project", "Unable to list endpoints.")
		return
	}
	h.writeEndpointList(w, r, endpoints, true, appidentity.ListPage{})
}

func (h handler) checkProjectEndpoint(w http.ResponseWriter, r *http.Request) {
	err := h.service.CheckProjectEndpoint(authToken(r), pathParam(r, "projectID"), pathParam(r, "endpointID"))
	h.writeNoContent(w, r, err, "identity:check_endpoint_in_project")
}

func (h handler) addProjectEndpoint(w http.ResponseWriter, r *http.Request) {
	err := h.service.AddProjectEndpoint(authToken(r), pathParam(r, "projectID"), pathParam(r, "endpointID"))
	h.writeNoContent(w, r, err, "identity:add_endpoint_to_project")
}

func (h handler) removeProjectEndpoint(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemoveProjectEndpoint(authToken(r), pathParam(r, "projectID"), pathParam(r, "endpointID"))
	h.writeNoContent(w, r, err, "identity:remove_endpoint_from_project")
}

func (h handler) listEndpointProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := h.service.ListEndpointProjects(authToken(r), pathParam(r, "endpointID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_projects_for_endpoint", "Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects, appidentity.ListPage{}))
}

func (h handler) listEndpointGroups(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := endpointGroupListQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	groups, err := h.service.ListEndpointGroups(token,
		appidentity.NewListFilters(query, appidentity.EndpointGroupListFilters...))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoint_groups", "Unable to list endpoint groups.")
		return
	}
	h.writeEndpointGroupList(w, r, groups)
}

func (h handler) getEndpointGroup(w http.ResponseWriter, r *http.Request) {
	group, err := h.service.GetEndpointGroup(authToken(r), pathParam(r, "groupID"))
	h.writeEndpointGroup(w, r, http.StatusOK, group, err, "identity:get_endpoint_group")
}

func (h handler) createEndpointGroup(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, endpointGroupCreateSchema)
	if !ok {
		return
	}
	group, err := h.service.CreateEndpointGroup(token, member(body, "endpoint_group"))
	h.writeEndpointGroup(w, r, http.StatusCreated, group, err, "identity:create_endpoint_group")
}

func (h handler) updateEndpointGroup(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, endpointGroupUpdateSchema)
	if !ok {
		return
	}
	group, err := h.service.UpdateEndpointGroup(token, pathParam(r, "groupID"), member(body, "endpoint_group"))
	h.writeEndpointGroup(w, r, http.StatusOK, group, err, "identity:update_endpoint_group")
}

func (h handler) deleteEndpointGroup(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteEndpointGroup(authToken(r), pathParam(r, "groupID"))
	h.writeNoContent(w, r, err, "identity:delete_endpoint_group")
}

func (h handler) listEndpointGroupEndpoints(w http.ResponseWriter, r *http.Request) {
	endpoints, err := h.service.ListEndpointGroupEndpoints(authToken(r), pathParam(r, "groupID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoints_associated_with_endpoint_group",
			"Unable to list endpoints.")
		return
	}
	h.writeEndpointList(w, r, endpoints, true, appidentity.ListPage{})
}

func (h handler) listEndpointGroupProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := h.service.ListEndpointGroupProjects(authToken(r), pathParam(r, "groupID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_projects_associated_with_endpoint_group",
			"Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects, appidentity.ListPage{}))
}

func (h handler) listProjectEndpointGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := h.service.ListProjectEndpointGroups(authToken(r), pathParam(r, "projectID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoint_groups_for_project",
			"Unable to list endpoint groups.")
		return
	}
	h.writeEndpointGroupList(w, r, groups)
}

func (h handler) getProjectEndpointGroup(w http.ResponseWriter, r *http.Request) {
	association, err := h.service.GetProjectEndpointGroup(authToken(r),
		pathParam(r, "groupID"), pathParam(r, "projectID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_endpoint_group_in_project",
			"Unable to get the endpoint group association.")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Association map[string]any `json:"project_endpoint_group"`
	}{Association: map[string]any{
		"endpoint_group_id": association.EndpointGroupID,
		"project_id":        association.ProjectID,
		"links": projectLinks{Self: "/OS-EP-FILTER/endpoint_groups/" + association.EndpointGroupID +
			"/projects/" + association.ProjectID},
	}})
}

func (h handler) addProjectEndpointGroup(w http.ResponseWriter, r *http.Request) {
	err := h.service.AddProjectEndpointGroup(authToken(r), pathParam(r, "groupID"), pathParam(r, "projectID"))
	h.writeNoContent(w, r, err, "identity:add_endpoint_group_to_project")
}

func (h handler) removeProjectEndpointGroup(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemoveProjectEndpointGroup(authToken(r), pathParam(r, "groupID"), pathParam(r, "projectID"))
	h.writeNoContent(w, r, err, "identity:remove_endpoint_group_from_project")
}

func (h handler) writeNoContent(w http.ResponseWriter, r *http.Request, err error, action string) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to complete the request.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeEndpointGroup(
	w http.ResponseWriter, r *http.Request, status int, group domainidentity.EndpointGroup, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the endpoint group.")
		return
	}
	writeJSON(w, r, status, struct {
		Group map[string]any `json:"endpoint_group"`
	}{Group: h.endpointGroupBody(r, group)})
}

func (h handler) writeEndpointGroupList(w http.ResponseWriter, r *http.Request, groups []domainidentity.EndpointGroup) {
	bodies := make([]map[string]any, 0, len(groups))
	for _, group := range groups {
		bodies = append(bodies, h.endpointGroupBody(r, group))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Groups []map[string]any `json:"endpoint_groups"`
		Links  projectListLinks `json:"links"`
	}{Groups: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) endpointGroupBody(r *http.Request, group domainidentity.EndpointGroup) map[string]any {
	body := appidentity.EndpointGroupTarget(group)
	body["links"] = projectLinks{Self: h.endpointURL(r, endpointFilterPath+"/endpoint_groups/"+group.ID)}
	return body
}
