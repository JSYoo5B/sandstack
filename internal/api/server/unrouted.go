package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

type unroutedService struct {
	path        string
	handler     http.Handler
	ownsMethods bool
	refuse      http.Handler
}

func registerUnrouted(router *chi.Mux, services ...unroutedService) {
	find := func(path string) (unroutedService, bool) {
		for _, service := range services {
			if strings.HasPrefix(path, service.path+"/") {
				return service, true
			}
		}
		return unroutedService{}, false
	}
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if service, ok := find(r.URL.Path); ok {
			service.handler.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		if service, ok := find(r.URL.Path); ok && service.ownsMethods {
			service.handler.ServeHTTP(w, r)
			return
		}
		if service, ok := find(r.URL.Path); ok && service.refuse != nil {
			service.refuse.ServeHTTP(w, r)
			return
		}
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		for _, method := range []string{
			http.MethodConnect, http.MethodDelete, http.MethodGet, http.MethodHead, http.MethodOptions,
			http.MethodPatch, http.MethodPost, http.MethodPut, http.MethodTrace,
		} {
			if router.Match(chi.NewRouteContext(), method, path) {
				w.Header().Add("Allow", method)
			}
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
}
