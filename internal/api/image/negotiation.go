package image

import (
	"net/http"
	"slices"
	"strings"
)

const versionsPath = CatalogPath + "/versions"

// negotiatedVersions are the path prefixes Glance routes to its v2 API without
// an image cache or multiple stores.
var negotiatedVersions = []string{
	"v2", "v2.0", "v2.1", "v2.2", "v2.3", "v2.4", "v2.5", "v2.6", "v2.7", "v2.9", "v2.15", "v2.17",
}

// NegotiateVersion selects the Image API by the first path segment, before
// authentication. An unknown segment returns the version choices.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/middleware/version_negotiation.py#L41-L75
func NegotiateVersion(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, mounted := strings.CutPrefix(r.URL.Path, CatalogPath+"/")
		segment, tail, _ := strings.Cut(rest, "/")
		if !mounted || rest == "" || (segment == "v2" && len(rest) > len(segment)) {
			next.ServeHTTP(w, r)
			return
		}
		target := *r.URL
		target.RawPath = ""
		switch {
		case segment == "versions":
			target.Path = versionsPath
		case slices.Contains(negotiatedVersions, segment):
			target.Path = Path + "/" + tail
			if raw := r.URL.RawPath; raw != "" {
				_, escaped, _ := strings.Cut(strings.TrimPrefix(raw, CatalogPath+"/"), "/")
				target.RawPath = Path + "/" + escaped
			}
		default:
			target.Path = CatalogPath
		}
		negotiated := r.WithContext(r.Context())
		negotiated.URL = &target
		next.ServeHTTP(w, negotiated)
	})
}
