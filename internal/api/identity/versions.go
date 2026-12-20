package identity

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

const identityBasePath = "/identity"

const discoveryMethodNotAllowed = "<!doctype html>\n<html lang=en>\n<title>405 Method Not Allowed</title>\n" +
	"<h1>Method Not Allowed</h1>\n<p>The method is not allowed for the requested URL.</p>\n"

type discoveryVersion struct {
	ID         string               `json:"id"`
	Status     string               `json:"status"`
	Updated    string               `json:"updated"`
	Links      []discoveryLink      `json:"links"`
	MediaTypes []discoveryMediaType `json:"media-types"`
}

type discoveryVersions struct {
	Values []discoveryVersion `json:"values"`
}

type discoveryLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

type discoveryMediaType struct {
	Base string `json:"base"`
	Type string `json:"type"`
}

func registerVersions(router chi.Router, h handler) {
	for _, path := range []string{identityBasePath, identityBasePath + "/", identityPath, identityPath + "/"} {
		router.HandleFunc(path, h.versionEndpoint)
	}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py#L28-L102
func (h handler) versionEndpoint(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	default:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(discoveryMethodNotAllowed)))
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = w.Write([]byte(discoveryMethodNotAllowed))
		return
	}
	root := r.URL.Path == identityBasePath || r.URL.Path == identityBasePath+"/"
	if prefersJSONHome(strings.Join(r.Header.Values("Accept"), ", ")) {
		document := jsonHomeV3
		if root {
			document = jsonHomeRoot
		}
		writeDiscovery(w, r, http.StatusOK, jsonHomeMediaType, document)
		return
	}
	self := h.endpointURL(r, identityPath) + "/"
	version := discoveryVersion{
		ID: "v3.14", Status: "stable", Updated: "2020-04-07T00:00:00Z",
		Links:      []discoveryLink{{Rel: "self", Href: self}},
		MediaTypes: []discoveryMediaType{{Base: "application/json", Type: "application/vnd.openstack.identity-v3+json"}},
	}
	status := http.StatusOK
	var body any = struct {
		Version discoveryVersion `json:"version"`
	}{Version: version}
	if root {
		status = http.StatusMultipleChoices
		w.Header().Set("Location", self)
		body = struct {
			Versions discoveryVersions `json:"versions"`
		}{Versions: discoveryVersions{Values: []discoveryVersion{version}}}
	}
	data, _ := json.Marshal(body)
	writeDiscovery(w, r, status, jsonMediaType, data)
}

// Buffering makes HEAD preserve the same length as GET, as Flask does for
// these explicit Response objects. Unlike resource responses, discovery does
// not add a Cache-Control policy.
func writeDiscovery(w http.ResponseWriter, r *http.Request, status int, mediaType string, data []byte) {
	data = append(slices.Clip(data), '\n')
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
