package compute

import "net/http"

const (
	versionID          = "v2.1"
	versionUpdated     = "2013-07-23T11:33:21Z"
	versionDescribedBy = "http://docs.openstack.org/"
)

type versionLink struct {
	Rel  string `json:"rel"`
	Type string `json:"type,omitempty"`
	Href string `json:"href"`
}

type versionMediaType struct {
	Base string `json:"base"`
	Type string `json:"type"`
}

type versionSummary struct {
	ID         string        `json:"id"`
	Status     string        `json:"status"`
	Version    string        `json:"version"`
	MinVersion string        `json:"min_version"`
	Updated    string        `json:"updated"`
	Links      []versionLink `json:"links"`
}

type versionDocument struct {
	ID         string             `json:"id"`
	Status     string             `json:"status"`
	Version    string             `json:"version"`
	MinVersion string             `json:"min_version"`
	Updated    string             `json:"updated"`
	Links      []versionLink      `json:"links"`
	MediaTypes []versionMediaType `json:"media-types"`
}

func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		Versions []versionSummary `json:"versions"`
	}{Versions: []versionSummary{{
		ID:         versionID,
		Status:     "CURRENT",
		Version:    maxMicroversion.String(),
		MinVersion: baselineMicroversion.String(),
		Updated:    versionUpdated,
		Links:      []versionLink{{Rel: "self", Href: h.endpointURL(r, Path+"/")}},
	}}})
}

func (h handler) showVersionDocument(w http.ResponseWriter, r *http.Request) {
	if _, ok := acceptVersion(w, r, maxMicroversion); !ok {
		return
	}
	h.writeVersionDocument(w, r)
}

func (h handler) showProjectVersionDocument(w http.ResponseWriter, r *http.Request, _ requestScope) {
	h.writeVersionDocument(w, r)
}

func (h handler) writeVersionDocument(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		Version versionDocument `json:"version"`
	}{Version: versionDocument{
		ID:         versionID,
		Status:     "CURRENT",
		Version:    maxMicroversion.String(),
		MinVersion: baselineMicroversion.String(),
		Updated:    versionUpdated,
		Links: []versionLink{
			{Rel: "self", Href: h.endpointURL(r, Path+"/")},
			{Rel: "describedby", Type: "text/html", Href: versionDescribedBy},
		},
		MediaTypes: []versionMediaType{{
			Base: "application/json",
			Type: "application/vnd.openstack.compute+json;version=2.1",
		}},
	}})
}
