package compute

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

type serversResponse struct {
	Servers []any          `json:"servers"`
	Links   []resourceLink `json:"servers_links,omitempty"`
}

type serverSummaryBody struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Links []resourceLink `json:"links"`
}

func (h handler) listServersBasic(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.listServers(w, r, scope, false)
}

func (h handler) listServersDetailed(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.listServers(w, r, scope, true)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L366
func (h handler) listServers(w http.ResponseWriter, r *http.Request, scope requestScope, detailed bool) {
	options, fault := parseVersionedServerListQuery(r.URL.RawQuery, scope.version)
	if fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	rule := "os_compute_api:servers:index"
	if detailed {
		rule = "os_compute_api:servers:detail"
	}
	if !h.authorize(w, scope, rule, nil) {
		return
	}
	allFilters := h.policy.Authorize("os_compute_api:servers:allow_all_filters", scope.credentials, nil) == nil
	options.applyAttributeFilters(allFilters, scope.version)
	if allFilters && len(options.invalidFields) > 0 {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid filter field: "+options.invalidFields[0]+".")
		return
	}
	if options.unknownStatus && scope.version.atLeast(38) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid status value")
		return
	}
	if options.unknownStatus {
		writeJSON(w, http.StatusOK, serversResponse{Servers: []any{}})
		return
	}
	if changesOutOfOrder(options.page.Filter.ChangesSince, options.page.Filter.ChangesBefore) {
		writeFault(w, http.StatusBadRequest, "badRequest", changesOrderFault)
		return
	}
	admin := h.policy.Authorize("context_is_admin", scope.credentials, nil) == nil
	if options.listsDeletedOnly() && !admin {
		writeFault(w, http.StatusForbidden, "forbidden", "Only administrators may list deleted instances")
		return
	}
	allTenants, fault := parseAllTenants(options.allTenants)
	if fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	projectID := scope.projectID
	if allTenants {
		if !h.authorize(w, scope, rule+":get_all_tenants", nil) {
			return
		}
		options.page.Filter.AllProjects = true
		if allFilters && options.project != nil {
			options.page.Filter.AllProjects = false
			projectID = *options.project
		}
	}
	if options.limitFault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", options.limitFault)
		return
	}
	if options.adminSortKey != "" && !admin {
		writeFault(w, http.StatusForbidden, "forbidden",
			"Only administrators can sort servers by "+options.adminSortKey)
		return
	}
	if options.sortFault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", options.sortFault)
		return
	}
	if field := options.unsupportedFilter(allFilters, scope.version); field != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", "The server list filter "+field+" is not supported.")
		return
	}
	listOptions := appcompute.ServerListOptions{PageOptions: options.page, IP: options.ip, IP6: options.ip6}
	if !detailed {
		page, err := h.servers.ListBasicPage(projectID, listOptions)
		if writeServerListError(w, options.page.Marker, err) {
			return
		}
		projectPath := computeProjectPath(scope.pathProject)
		response := serversResponse{
			Servers: make([]any, len(page.Servers)),
			Links:   h.serverListLinks(r, scope.pathProject, false, options.query, page.NextMarker),
		}
		for i, server := range page.Servers {
			response.Servers[i] = serverSummaryBody{
				ID:    server.ID,
				Name:  server.Name,
				Links: h.serverLinks(r, server.ID, projectPath),
			}
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	page, err := h.servers.ListPage(projectID, listOptions)
	if writeServerListError(w, options.page.Marker, err) {
		return
	}
	view := h.serverView(scope, "")
	view.extended = h.policy.Authorize(extendedAttributesRule, scope.credentials, nil) == nil
	view.hostStatus = h.policy.Authorize(hostStatusRule, scope.credentials, nil) == nil
	response := serversResponse{
		Servers: make([]any, len(page.Servers)),
		Links:   h.serverListLinks(r, scope.pathProject, true, options.query, page.NextMarker),
	}
	for i, server := range page.Servers {
		response.Servers[i] = h.detailedServer(r, server, scope.pathProject, view)
	}
	writeJSON(w, http.StatusOK, response)
}

func writeServerListError(w http.ResponseWriter, marker string, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, appcompute.ErrServerMarkerNotFound) {
		writeFault(w, http.StatusBadRequest, "badRequest", fmt.Sprintf("marker [%s] not found", marker))
	} else {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list servers.")
	}
	return true
}

func (h handler) serverListLinks(
	r *http.Request, projectID string, detailed bool, query url.Values, marker string,
) []resourceLink {
	if marker == "" {
		return nil
	}
	path := Path + computeProjectPath(projectID) + "/servers"
	if detailed {
		path += "/detail"
	}
	query.Set("marker", marker)
	return []resourceLink{{Rel: "next", Href: h.endpointURL(r, path) + "?" + query.Encode()}}
}
