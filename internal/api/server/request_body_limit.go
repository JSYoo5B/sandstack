package server

import (
	"net/http"
	"strings"

	apicompute "github.com/JSYoo5B/sandstack/internal/api/compute"
	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	// maxServiceBody is oslo.middleware's default max_request_body_size.
	maxServiceBody = 114688
	// oslo.middleware raises its message without filling in the placeholder.
	tooLargeExplanation = "Request is too large. Larger than max_request_body_size (%s)."
)

// limitDeclaredBodies refuses a Content-Length over the limit ahead of
// authentication in the services whose pipeline loads the sizelimit filter.
// Neutron and Glance load none.
// https://github.com/openstack/oslo.middleware/blob/464357252b64453aafec004b8c08983907ac7c86/oslo_middleware/sizelimit.py
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/etc/nova/api-paste.ini#L31-L37
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/etc/cinder/api-paste.ini#L15
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/core.py#L42-L62
func limitDeclaredBodies(next http.Handler) http.Handler {
	compute := []string{"X-Compute-Request-Id", "X-Openstack-Request-Id"}
	pipelines := []struct {
		prefix     string
		requestIDs []string
	}{
		{prefix: mountPath(apiidentity.KeystoneCatalogEntry().Path) + "/"},
		{prefix: apicompute.Path + "/", requestIDs: compute},
		{prefix: apicompute.RootPath + "/v2/", requestIDs: compute},
		{prefix: apivolume.Path + "/", requestIDs: []string{"X-Openstack-Request-Id"}},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxServiceBody {
			for _, pipeline := range pipelines {
				if !strings.HasPrefix(r.URL.Path, pipeline.prefix) {
					continue
				}
				id := openstackRequestID()
				for _, header := range pipeline.requestIDs {
					w.Header().Set(header, id)
				}
				webob.Write(w, r, http.StatusRequestEntityTooLarge, tooLargeExplanation, "")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
