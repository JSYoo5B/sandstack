package server

import (
	"net/http"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	apibaremetal "github.com/JSYoo5B/sandstack/internal/api/baremetal"
	apicompute "github.com/JSYoo5B/sandstack/internal/api/compute"
	apidns "github.com/JSYoo5B/sandstack/internal/api/dns"
	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	apikeymanager "github.com/JSYoo5B/sandstack/internal/api/keymanager"
	apiloadbalancer "github.com/JSYoo5B/sandstack/internal/api/loadbalancer"
	apinetwork "github.com/JSYoo5B/sandstack/internal/api/network"
	apiplacement "github.com/JSYoo5B/sandstack/internal/api/placement"
	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func authTokenMiddleware(
	identityService *appidentity.Service, endpointURL func(*http.Request, string) string,
) func(http.Handler) http.Handler {
	identityURL := func(r *http.Request) string {
		return endpointURL(r, mountPath(apiidentity.KeystoneCatalogEntry().Path))
	}
	refuse := authtoken.Refuse(identityURL)
	service := func(kind, path string) authtoken.Service {
		return authtoken.Service{Type: kind, Mount: mountPath(path), VersionsAreAnonymous: true, Refuse: refuse}
	}
	image := service("image", apiimage.CatalogPath)
	image.Refuse = func(w http.ResponseWriter, r *http.Request) {
		apiimage.WriteUnauthorized(w, r, authtoken.Challenge(identityURL(r)))
	}
	identified := func(kind, path string, headers ...string) authtoken.Service {
		refused := service(kind, path)
		refused.Refuse = func(w http.ResponseWriter, r *http.Request) {
			id := openstackRequestID()
			for _, header := range headers {
				w.Header().Set(header, id)
			}
			refuse(w, r)
		}
		return refused
	}
	compute := identified("compute", apicompute.Path, "X-Compute-Request-Id", "X-Openstack-Request-Id")
	compute.AnonymousPaths = []string{"/v2", "/v2/", "/v2.1", "/v2.1/"}
	compute.GuardedPrefixes = []string{"/v2/", "/v2.1/"}
	identity := service("identity", apiidentity.KeystoneCatalogEntry().Path)
	identity.VersionsAreAnonymous, identity.TrimsSlashes, identity.Refuse = false, true, refuse
	placement := identified("placement", apiplacement.Path, "X-Openstack-Request-Id")
	placement.VersionsAreAnonymous, placement.AnonymousPaths = false, []string{"", "/"}
	bareMetal := identified(
		"baremetal", apibaremetal.CatalogPath, "X-Openstack-Request-Id", "Openstack-Request-Id")
	bareMetal.VersionsAreAnonymous = false
	bareMetal.AnonymousPaths = []string{"", "/", "/v1", "/v1/"}
	return authtoken.Middleware(identityService.AuthorizeServiceRequest,
		identity,
		compute,
		identified("network", apinetwork.CatalogPath, "X-Openstack-Request-Id"),
		image,
		identified("block-storage", apivolume.Path, "X-Openstack-Request-Id"),
		identified("key-manager", apikeymanager.Path, "X-Openstack-Request-Id"),
		service("load-balancer", apiloadbalancer.CatalogPath),
		identified("dns", apidns.CatalogPath, "X-Openstack-Request-Id"),
		placement,
		bareMetal,
	)
}

// mountPath is the first segment of a catalog path.
func mountPath(path string) string {
	if end := strings.IndexByte(path[1:], '/'); end >= 0 {
		return path[:end+1]
	}
	return path
}
