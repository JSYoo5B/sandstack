package compute

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

type serversResponse struct {
	Servers []serverBody   `json:"servers"`
	Links   []resourceLink `json:"servers_links,omitempty"`
}

type serverSummaryBody struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Links []resourceLink `json:"links"`
}

func (h handler) listServersBasic(w http.ResponseWriter, r *http.Request, scope requestScope) {
	options, fault := parseServerListQuery(r.URL.RawQuery)
	if fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	if !h.authorize(w, scope, "os_compute_api:servers:index", nil) {
		return
	}
	page, err := h.servers.ListBasicPage(scope.projectID, appcompute.ServerListOptions{
		PageOptions: options.page, IP: options.ip,
	})
	if writeServerListError(w, options.page.Marker, err) {
		return
	}
	servers := page.Servers
	summaries := make([]serverSummaryBody, len(servers))
	projectPath := computeProjectPath(scope.pathProject)
	for i, server := range servers {
		summaries[i] = serverSummaryBody{
			ID:    server.ID,
			Name:  server.Name,
			Links: h.serverLinks(r, server.ID, projectPath),
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Servers []serverSummaryBody `json:"servers"`
		Links   []resourceLink      `json:"servers_links,omitempty"`
	}{
		Servers: summaries,
		Links:   h.serverListLinks(r, scope.pathProject, false, options.query, page.NextMarker),
	})
}

func (h handler) listServersDetailed(w http.ResponseWriter, r *http.Request, scope requestScope) {
	options, fault := parseServerListQuery(r.URL.RawQuery)
	if fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	if !h.authorize(w, scope, "os_compute_api:servers:detail", nil) {
		return
	}
	page, err := h.servers.ListPage(scope.projectID, appcompute.ServerListOptions{
		PageOptions: options.page, IP: options.ip,
	})
	if writeServerListError(w, options.page.Marker, err) {
		return
	}
	servers := page.Servers
	response := serversResponse{
		Servers: make([]serverBody, len(servers)),
		Links:   h.serverListLinks(r, scope.pathProject, true, options.query, page.NextMarker),
	}
	for i, server := range servers {
		response.Servers[i] = h.serverBody(r, server, scope.pathProject)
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
