package image

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

var routedMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	http.MethodOptions,
}

type rejectedRoute struct{ path, allowed string }

// rejectedRoutes lists the Allow value Glance answers for every other method.
// Its image location route names POST only.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py
func rejectedRoutes() []rejectedRoute {
	image := imageListPath + "/{imageID}"
	namespace := metadefNamespacesPath + "/{namespace}"
	routes := []rejectedRoute{
		{imageListPath, "GET, POST"},
		{image, "GET, PATCH, DELETE"},
		{image + "/import", "POST"},
		{Path + "/stores/{storeID}/{imageID}", "DELETE"},
		{image + "/actions/deactivate", "POST"},
		{image + "/actions/reactivate", "POST"},
		{image + "/file", "GET, PUT"},
		{image + "/stage", "PUT"},
		{image + "/tags/{tag}", "PUT, DELETE"},
		{image + "/members", "GET, POST"},
		{image + "/members/{memberID}", "GET, PUT, DELETE"},
		{Path + "/tasks", "GET, POST"},
		{Path + "/tasks/{taskID}", "GET, DELETE"},
		{importInfoPath, "GET"},
		{importDetailInfoPath, "GET"},
		{storesInfoPath, "GET"},
		{storesDetailInfoPath, "GET"},
		{Path + "/metadefs/resource_types", "GET"},
		{namespace + "/resource_types", "GET, POST"},
		{namespace + "/resource_types/{resourceType}", "DELETE"},
		{metadefNamespacesPath, "GET, POST"},
		{namespace, "GET, PUT, DELETE"},
		{namespace + "/properties", "GET, POST, DELETE"},
		{namespace + "/properties/{property}", "GET, PUT, DELETE"},
		{namespace + "/objects", "GET, POST, DELETE"},
		{namespace + "/objects/{object}", "GET, PUT, DELETE"},
		{namespace + "/tags", "GET, POST, DELETE"},
		{namespace + "/tags/{tag}", "GET, POST, PUT, DELETE"},
	}
	for _, schema := range []string{
		"image", "images", "member", "members", "task", "tasks", "metadefs/namespace", "metadefs/namespaces",
		"metadefs/resource_type", "metadefs/resource_types", "metadefs/property", "metadefs/properties",
		"metadefs/object", "metadefs/objects", "metadefs/tag", "metadefs/tags",
	} {
		routes = append(routes, rejectedRoute{Path + "/schemas/" + schema, "GET"})
	}
	return routes
}

// registerRejectedMethods answers the methods no operation serves. Glance
// matches the task and usage subresources for GET only, so they answer 404.
func registerRejectedMethods(router chi.Router, h handler) {
	register := func(path string, allowed []string, next http.HandlerFunc) {
		for _, method := range routedMethods {
			if !slices.Contains(allowed, method) {
				router.Method(method, path, next)
			}
		}
	}
	for _, route := range rejectedRoutes() {
		register(route.path, strings.Split(route.allowed, ", "), h.withProject(rejectMethod(route.allowed)))
	}
	// The location listing is served although Allow does not name it.
	locations := imageListPath + "/{imageID}/locations"
	register(locations, []string{http.MethodGet, http.MethodPost}, h.withProject(rejectMethod("POST")))
	for _, path := range []string{imageListPath + "/{imageID}/tasks", usageInfoPath} {
		register(path, []string{http.MethodGet}, h.withProject(showNotFound))
	}
}

func rejectMethod(allowed string) func(http.ResponseWriter, *http.Request, app.Caller) {
	return func(w http.ResponseWriter, r *http.Request, _ app.Caller) {
		const middle = " is not allowed for this resource. <br /><br />\n"
		w.Header().Set("Allow", allowed)
		webob.WriteBody(w, r, http.StatusMethodNotAllowed, "The method "+r.Method+middle,
			"The method "+webob.EscapeHTML(r.Method)+middle)
	}
}

// showNotFound also answers single-store deletion, which needs multiple stores.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L966-L969
func showNotFound(w http.ResponseWriter, r *http.Request, _ app.Caller) {
	writeError(w, r, resourceNotFound, http.StatusNotFound)
}
