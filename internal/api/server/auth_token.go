package server

import (
	"net/http"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	apicompute "github.com/JSYoo5B/sandstack/internal/api/compute"
	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	apinetwork "github.com/JSYoo5B/sandstack/internal/api/network"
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
	identity := service("identity", apiidentity.KeystoneCatalogEntry().Path)
	identity.VersionsAreAnonymous, identity.Refuse = false, refuse
	return authtoken.Middleware(identityService.AuthorizeServiceRequest,
		identity,
		service("compute", apicompute.Path),
		service("network", apinetwork.CatalogPath),
		image,
		service("block-storage", apivolume.Path),
	)
}

// mountPath is the first segment of a catalog path.
func mountPath(path string) string {
	if end := strings.IndexByte(path[1:], '/'); end >= 0 {
		return path[:end+1]
	}
	return path
}
