package identity

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

const (
	unknownURLPage = "<!doctype html>\n<html lang=en>\n<title>404 Not Found</title>\n<h1>Not Found</h1>\n" +
		"<p>The requested URL was not found on the server. If you entered the URL manually please check " +
		"your spelling and try again.</p>\n"
	refusedMethodBody = `{"message": "The method is not allowed for the requested URL."}` + "\n"
)

// RegisterUnrouted answers unknown URLs, unregistered methods and OPTIONS as
// Keystone's Flask application does.
// Source: keystone/server/flask/common.py at f6ee80e153b7309b04bca598846431fe9c4a7249.
func RegisterUnrouted(router *chi.Mux) {
	router.NotFound(writeUnknownURL)
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		allowed := allowedMethods(router, r)
		if len(allowed) == 0 {
			writeUnknownURL(w, r)
			return
		}
		w.Header().Set("Allow", strings.Join(append(allowed, http.MethodOptions), ", "))
		if r.Method == http.MethodOptions {
			writeFlaskBody(w, http.StatusOK, "text/html; charset=utf-8", "")
			return
		}
		writeFlaskBody(w, http.StatusMethodNotAllowed, "application/json", refusedMethodBody)
	})
}

func allowedMethods(router chi.Routes, r *http.Request) []string {
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	var allowed []string
	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	} {
		if router.Match(chi.NewRouteContext(), method, path) {
			allowed = append(allowed, method)
		}
	}
	return allowed
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L360-L364
func refusePostOnlyRead(router chi.Router, path string) {
	getAndHead(router, path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(refusedMethodBody)))
		w.WriteHeader(http.StatusMethodNotAllowed)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, refusedMethodBody)
		}
	})
}

func writeUnknownURL(w http.ResponseWriter, _ *http.Request) {
	writeFlaskBody(w, http.StatusNotFound, "text/html; charset=utf-8", unknownURLPage)
}

func writeFlaskBody(w http.ResponseWriter, status int, mediaType, body string) {
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
