package volume

import (
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// refuseUndecodableQuery stands where Cinder first reads the parameters, which
// WebOb decodes only then.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/middleware/fault.py#L45-L50
func refuseUndecodableQuery(w http.ResponseWriter, r *http.Request) bool {
	if webob.IsUTF8Query(r.URL.RawQuery) {
		return false
	}
	writeFault(w, http.StatusBadRequest, "badRequest", "Error decoding your request. Either the URL or the "+
		"request body contained characters that could not be decoded by Cinder.")
	return true
}
