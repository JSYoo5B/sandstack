package image

import "net/http"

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
	links := []versionLink{{Rel: "self", Href: h.endpointURL(r, Path+"/")}}
	versions := make([]versionInfo, 0, len(supportedVersions))
	for _, version := range supportedVersions {
		versions = append(versions, versionInfo{ID: version.id, Status: version.status, Links: links})
	}
	writeJSON(w, http.StatusMultipleChoices, struct {
		Versions []versionInfo `json:"versions"`
	}{Versions: versions})
}

func showStoresInfo(w http.ResponseWriter, r *http.Request, _ string) {
	writeError(w, r, "Multi backend is not supported at this site.", http.StatusNotFound)
}

func showImportDetailInfo(w http.ResponseWriter, r *http.Request, _ string) {
	writeError(w, r, "You are not authorized to complete import_info_detail action.", http.StatusForbidden)
}

func showUsageInfo(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSON(w, http.StatusOK, struct {
		Usage map[string]any `json:"usage"`
	}{Usage: map[string]any{}})
}
