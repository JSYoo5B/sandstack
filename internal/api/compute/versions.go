package compute

import (
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const (
	legacyPath         = computeRoot + "/v2"
	versionID          = "v2.1"
	versionUpdated     = "2013-07-23T11:33:21Z"
	versionDescribedBy = "http://docs.openstack.org/"
)

var rootMediaTypes = []string{"*/*", "application/*", "application/json", "application/vnd.openstack.compute+json"}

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

type versionChoice struct {
	ID         string             `json:"id"`
	Status     string             `json:"status"`
	Links      []versionLink      `json:"links"`
	MediaTypes []versionMediaType `json:"media-types"`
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

// Nova dispatches the version documents for every method.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L75-L128
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L505-L660
func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	if !acceptRequestBody(w, r) {
		return
	}
	if namedRootVersion(r.Header) == versionID {
		h.writeVersionDocument(w, r)
		return
	}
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

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/urlmap.py
func namedRootVersion(header http.Header) string {
	_, parameters, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err == nil && "v"+parameters["version"] == versionID {
		return versionID
	}
	best, named := 0.0, ""
	for _, element := range strings.Split(strings.Join(header.Values("Accept"), ","), ",") {
		mediaType, parameters, err := mime.ParseMediaType(element)
		if err != nil || !slices.Contains(rootMediaTypes, mediaType) {
			continue
		}
		quality, err := strconv.ParseFloat(parameters["q"], 64)
		if err != nil {
			quality = 1
		}
		if quality > best {
			best, named = quality, "v"+parameters["version"]
		}
	}
	return named
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini#L20-L31
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/versions.py#L30-L93
func VersionChoices(endpointURL func(*http.Request, string) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == legacyPath || strings.HasPrefix(r.URL.Path, legacyPath+"/") {
			http.NotFound(w, r)
			return
		}
		if !acceptRequestBody(w, r) {
			return
		}
		writeJSON(w, http.StatusMultipleChoices, struct {
			Choices []versionChoice `json:"choices"`
		}{Choices: []versionChoice{{
			ID:     versionID,
			Status: "CURRENT",
			Links: []versionLink{{
				Rel: "self", Href: endpointURL(r, Path+"/") + strings.Trim(r.URL.EscapedPath(), "/"),
			}},
			MediaTypes: versionMediaTypes(),
		}}})
	}
}

func versionMediaTypes() []versionMediaType {
	return []versionMediaType{{
		Base: "application/json",
		Type: "application/vnd.openstack.compute+json;version=2.1",
	}}
}

func (h handler) showVersionDocument(w http.ResponseWriter, r *http.Request) {
	if _, ok := acceptVersion(w, r, maxMicroversion); !ok || !acceptRequestBody(w, r) {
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
		MediaTypes: versionMediaTypes(),
	}})
}
