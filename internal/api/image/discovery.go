package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	storesInfoPath       = Path + "/info/stores"
	storesDetailInfoPath = storesInfoPath + "/detail"
	importDetailInfoPath = importInfoPath + "/detail"
	usageInfoPath        = Path + "/info/usage"
)

var supportedVersions = []struct{ id, status string }{
	{"v2.15", "CURRENT"},
	{"v2.9", "SUPPORTED"},
	{"v2.7", "SUPPORTED"},
	{"v2.6", "SUPPORTED"},
	{"v2.5", "SUPPORTED"},
	{"v2.4", "SUPPORTED"},
	{"v2.3", "SUPPORTED"},
	{"v2.2", "SUPPORTED"},
	{"v2.1", "SUPPORTED"},
	{"v2.0", "SUPPORTED"},
}

func (h handler) versions(w http.ResponseWriter, r *http.Request) {
	h.writeVersions(w, r, http.StatusMultipleChoices)
}

func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	h.writeVersions(w, r, http.StatusOK)
}

func (h handler) writeVersions(w http.ResponseWriter, r *http.Request, status int) {
	links := []versionLink{{Rel: "self", Href: h.endpointURL(r, Path+"/")}}
	versions := make([]versionInfo, 0, len(supportedVersions))
	for _, version := range supportedVersions {
		versions = append(versions, versionInfo{ID: version.id, Status: version.status, Links: links})
	}
	writeJSON(w, status, struct {
		Versions []versionInfo `json:"versions"`
	}{Versions: versions})
}

func showStoresInfo(w http.ResponseWriter, r *http.Request, _ app.Caller) {
	writeError(w, r, "Multi backend is not supported at this site.", http.StatusNotFound)
}

func (h handler) showImportDetailInfo(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	err := h.service.CheckImportInfoDetail(caller)
	var forbidden *app.ForbiddenError
	if errors.As(err, &forbidden) {
		writeError(w, r, forbidden.Error(), http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ImportMethods importMethodsBody `json:"import-methods"`
		Plugins       []any             `json:"plugins"`
	}{ImportMethods: importMethods(), Plugins: []any{}})
}

func showUsageInfo(w http.ResponseWriter, _ *http.Request, _ app.Caller) {
	writeJSON(w, http.StatusOK, struct {
		Usage map[string]any `json:"usage"`
	}{Usage: map[string]any{}})
}
