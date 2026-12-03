package volume

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const versionUpdated = "2023-08-31T00:00:00Z"

type versionDocument struct {
	ID         string             `json:"id"`
	Status     string             `json:"status"`
	Version    string             `json:"version"`
	MinVersion string             `json:"min_version"`
	Updated    string             `json:"updated"`
	Links      []versionLink      `json:"links"`
	MediaTypes []versionMediaType `json:"media-types"`
}

type versionLink struct {
	Rel  string `json:"rel"`
	Type string `json:"type,omitempty"`
	Href string `json:"href"`
}

type versionMediaType struct {
	Base string `json:"base"`
	Type string `json:"type"`
}

func (h handler) registerVersionRoutes(router chi.Router) {
	router.Get(serviceRoot, h.listAllVersions)
	router.Get(serviceRoot+"/", h.listAllVersions)
	router.Get(Path, h.listVersions)
	router.Get(Path+"/", h.listVersions)
}

func (h handler) listAllVersions(w http.ResponseWriter, r *http.Request) {
	h.writeVersions(w, r, http.StatusMultipleChoices)
}

func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	tokens := r.Header.Values("X-Auth-Token")
	if len(tokens) != 1 || tokens[0] == "" {
		writeUnauthorized(w)
		return
	}
	if _, err := h.projectForToken(tokens[0]); err != nil && !errors.Is(err, appidentity.ErrProjectScopeRequired) {
		writeUnauthorized(w)
		return
	}
	h.writeVersions(w, r, http.StatusOK)
}

func (h handler) writeVersions(w http.ResponseWriter, r *http.Request, status int) {
	if _, ok := acceptVersion(w, r, h.maxVersion); !ok {
		return
	}
	requestID := h.newRequestID()
	w.Header().Set("X-Openstack-Request-Id", requestID)
	w.Header().Set("X-Compute-Request-Id", requestID)
	writeJSON(w, status, struct {
		Versions []versionDocument `json:"versions"`
	}{Versions: []versionDocument{{
		ID:         "v3.0",
		Status:     "CURRENT",
		Version:    h.maxVersion.String(),
		MinVersion: minVersion.String(),
		Updated:    versionUpdated,
		Links: []versionLink{
			{Rel: "describedby", Type: "text/html", Href: "https://docs.openstack.org/"},
			{Rel: "self", Href: h.endpointURL(r, Path+"/")},
		},
		MediaTypes: []versionMediaType{{
			Base: "application/json",
			Type: "application/vnd.openstack.volume+json;version=3",
		}},
	}}})
}
