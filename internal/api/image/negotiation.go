package image

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const (
	versionsPath           = CatalogPath + "/versions"
	versionMediaTypePrefix = "application/vnd.openstack.images-"
)

var (
	acceptElementPattern = regexp.MustCompile(`^` + acceptToken + `/` + acceptToken +
		`([ \t]*;[ \t]*` + acceptToken + `(=(` + acceptToken + `|"[^"]*"))?)*$`)
	fullQualityPattern = regexp.MustCompile(`^[qQ]=1(\.0{0,3})?$`)
)

const acceptToken = "[-!#$%&'*+.^_`|~0-9A-Za-z]+"

// negotiatedVersions are the path prefixes Glance routes to its v2 API without
// an image cache or multiple stores.
var negotiatedVersions = []string{
	"v2", "v2.0", "v2.1", "v2.2", "v2.3", "v2.4", "v2.5", "v2.6", "v2.7", "v2.9", "v2.15", "v2.17",
}

// NegotiateVersion selects the Image API before authentication, by a
// versioned Accept media type or else by the first path segment. A media type
// leaves the path whole below v2. An unknown version returns the version
// choices.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/middleware/version_negotiation.py#L41-L75
func NegotiateVersion(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, mounted := strings.CutPrefix(r.URL.Path, CatalogPath+"/")
		mounted = mounted || r.URL.Path == CatalogPath
		segment, tail, _ := strings.Cut(rest, "/")
		version, byMediaType := mediaTypeVersion(r.Header.Values("Accept"))
		if !mounted || !byMediaType && (rest == "" || segment == "v2" && len(rest) > len(segment)) {
			next.ServeHTTP(w, r)
			return
		}
		if !byMediaType {
			version = segment
		}
		target := *r.URL
		target.RawPath = ""
		switch {
		case segment == "versions":
			target.Path = versionsPath
		case !slices.Contains(negotiatedVersions, version):
			target.Path = CatalogPath
		case byMediaType:
			target.Path = Path + "/" + rest
			if raw := r.URL.RawPath; raw != "" {
				target.RawPath = Path + "/" + strings.TrimPrefix(raw, CatalogPath+"/")
			}
		default:
			target.Path = Path + "/" + tail
			if raw := r.URL.RawPath; raw != "" {
				_, escaped, _ := strings.Cut(strings.TrimPrefix(raw, CatalogPath+"/"), "/")
				target.RawPath = Path + "/" + escaped
			}
		}
		negotiated := r.WithContext(r.Context())
		negotiated.URL = &target
		next.ServeHTTP(w, negotiated)
	})
}

// mediaTypeVersion reads the version from an Accept header as Glance does from
// WebOb's tidied form of it, where a list or a parameter other than q=1 stays
// part of the version and an invalid header is empty.
func mediaTypeVersion(values []string) (string, bool) {
	var elements []string
	for _, element := range strings.Split(strings.Join(values, ","), ",") {
		element = strings.Trim(element, " \t")
		if element == "" {
			continue
		}
		if !acceptElementPattern.MatchString(element) {
			return "", false
		}
		elements = append(elements, element)
	}
	if len(elements) == 0 {
		return "", false
	}
	parts := strings.Split(elements[0], ";")
	version, found := strings.CutPrefix(strings.TrimRight(parts[0], " \t"), versionMediaTypePrefix)
	if !found {
		return "", false
	}
	for _, parameter := range parts[1:] {
		if parameter = strings.Trim(parameter, " \t"); !fullQualityPattern.MatchString(parameter) {
			version += ";" + parameter
		}
	}
	return strings.Join(append([]string{version}, elements[1:]...), ", "), true
}
