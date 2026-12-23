package compute

import (
	_ "embed"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	legacyVersionID      = "v2.0"
	legacyVersionUpdated = "2025-07-04T12:00:00Z"
	extensionsPolicy     = "os_compute_api:extensions"
)

// The list is Nova's fixed one, whatever the deployment serves.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/extension_info.py
//
//go:embed extensions.json
var extensionDocument []byte

var extensions = mustDecodeExtensions(extensionDocument)

type extensionBody struct {
	Alias       string     `json:"alias"`
	Description string     `json:"description"`
	Links       []struct{} `json:"links"`
	Name        string     `json:"name"`
	Namespace   string     `json:"namespace"`
	Updated     string     `json:"updated"`
}

func mustDecodeExtensions(document []byte) []extensionBody {
	var decoded []extensionBody
	if err := json.Unmarshal(document, &decoded); err != nil {
		panic(err)
	}
	return decoded
}

func (h handler) registerDiscovery(router chi.Router, prefix string) {
	router.Get(prefix+"/extensions", h.withProject(closedQuery(h.listExtensions)))
	router.Get(prefix+"/extensions/{alias}", h.withProject(closedQuery(h.showExtension)))
	router.Get(prefix+"/versions/{versionID}", h.withProject(h.showVersion))
}

func (h handler) listExtensions(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorize(w, scope, extensionsPolicy, policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]extensionBody{"extensions": extensions})
}

func (h handler) showExtension(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, extensionsPolicy, policy.Target{}) {
		return
	}
	alias := pathParam(r, "alias")
	for _, extension := range extensions {
		if extension.Alias == alias {
			writeJSON(w, http.StatusOK, map[string]extensionBody{"extension": extension})
			return
		}
	}
	writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versionsV21.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L30-L70
func (h handler) showVersion(w http.ResponseWriter, r *http.Request, _ requestScope) {
	switch pathParam(r, "versionID") {
	case versionID:
		h.writeVersionDocument(w, r)
	case legacyVersionID:
		writeJSON(w, http.StatusOK, map[string]versionDocument{"version": {
			ID:      legacyVersionID,
			Status:  "DEPRECATED",
			Updated: legacyVersionUpdated,
			Links: []versionLink{
				{Rel: "self", Href: h.endpointURL(r, Path+"/")},
				{Rel: "describedby", Type: "text/html", Href: versionDescribedBy},
			},
			MediaTypes: []versionMediaType{{
				Base: "application/json",
				Type: "application/vnd.openstack.compute+json;version=2",
			}},
		}})
	default:
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
	}
}
