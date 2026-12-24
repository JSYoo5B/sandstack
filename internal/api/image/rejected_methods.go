package image

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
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
		{cachePath, "GET, DELETE"},
		{cachedImagePath, "DELETE, PUT"},
		{cachedNodesPath, "GET"},
		{image, "GET, PATCH, DELETE"},
		{image + "/import", "POST"},
		{Path + "/stores/{storeID}/{imageID}", "DELETE"},
		{Path + "/stores/{storeID}/{imageID}/tempurl", "GET"},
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
// matches the task and usage subresources for GET only, so they match no route.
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
	register(locationsPath, []string{http.MethodGet, http.MethodPost}, h.withProject(rejectMethod("POST")))
	for _, path := range getOnlyPaths {
		register(path, []string{http.MethodGet}, h.withProject(refuseUnmatched))
	}
}

const locationsPath = imageListPath + "/{imageID}/locations"

var getOnlyPaths = []string{imageListPath + "/{imageID}/tasks", usageInfoPath}

func RefuseMethod(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	h := handler{tokenContext: tokenContext, newRequestID: newRequestID}
	paths := chi.NewRouter()
	restoreMethod := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			requested := r.WithContext(r.Context())
			requested.Method, _ = r.Context().Value(requestedMethodKey{}).(string)
			next(w, requested)
		}
	}
	refuse := func(path string, next func(http.ResponseWriter, *http.Request, app.Caller)) {
		paths.Get(path, restoreMethod(h.withProject(next)))
	}
	for _, route := range rejectedRoutes() {
		refuse(route.path, rejectMethod(route.allowed))
	}
	refuse(locationsPath, rejectMethod("POST"))
	for _, path := range getOnlyPaths {
		refuse(path, refuseUnmatched)
	}
	paths.NotFound(restoreMethod(Unrouted(tokenContext, newRequestID)))

	return func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), requestedMethodKey{}, r.Method)
		routed := r.WithContext(context.WithValue(ctx, chi.RouteCtxKey, chi.NewRouteContext()))
		routed.Method = http.MethodGet
		paths.ServeHTTP(w, routed)
	}
}

type requestedMethodKey struct{}

func rejectMethod(allowed string) func(http.ResponseWriter, *http.Request, app.Caller) {
	return func(w http.ResponseWriter, r *http.Request, _ app.Caller) {
		const middle = " is not allowed for this resource. <br /><br />\n"
		w.Header().Set("Allow", allowed)
		webob.WriteBody(w, r, http.StatusMethodNotAllowed, "The method "+r.Method+middle,
			"The method "+webob.EscapeHTML(r.Method)+middle)
	}
}

func refuseUnmatched(w http.ResponseWriter, r *http.Request, _ app.Caller) {
	writeUnmatched(w, r)
}

// showNotFound also answers single-store deletion, which needs multiple stores.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L966-L969
func showNotFound(w http.ResponseWriter, r *http.Request, _ app.Caller) {
	writeError(w, r, resourceNotFound, http.StatusNotFound)
}
