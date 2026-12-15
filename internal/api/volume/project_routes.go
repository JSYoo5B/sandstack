package volume

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

type projectlessRouteKey struct{}

type linkProjectKey struct{}

type projectOptionalRouter struct {
	chi.Router
}

func (router projectOptionalRouter) Get(pattern string, handler http.HandlerFunc) {
	router.each(pattern, handler, router.Router.Get)
}

func (router projectOptionalRouter) Post(pattern string, handler http.HandlerFunc) {
	router.each(pattern, handler, router.Router.Post)
}

func (router projectOptionalRouter) Put(pattern string, handler http.HandlerFunc) {
	router.each(pattern, handler, router.Router.Put)
}

func (router projectOptionalRouter) Patch(pattern string, handler http.HandlerFunc) {
	router.each(pattern, handler, router.Router.Patch)
}

func (router projectOptionalRouter) Delete(pattern string, handler http.HandlerFunc) {
	router.each(pattern, handler, router.Router.Delete)
}

func (router projectOptionalRouter) each(
	pattern string, handler http.HandlerFunc, register func(string, http.HandlerFunc),
) {
	register(pattern, handler)
	rest, ok := strings.CutPrefix(pattern, projectPath)
	if !ok || rest == "" {
		return
	}
	register(Path+rest, func(w http.ResponseWriter, r *http.Request) {
		handler(w, r.WithContext(context.WithValue(r.Context(), projectlessRouteKey{}, true)))
	})
}

func routeProject(r *http.Request) (string, bool) {
	if projectless, _ := r.Context().Value(projectlessRouteKey{}).(bool); projectless {
		return "", false
	}
	return pathParam(r, "projectID"), true
}

func withLinkProject(r *http.Request, projectID string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), linkProjectKey{}, projectID))
}

func projectLinkPath(r *http.Request) string {
	if projectID, _ := r.Context().Value(linkProjectKey{}).(string); projectID != "" {
		return "/" + projectID
	}
	return ""
}
