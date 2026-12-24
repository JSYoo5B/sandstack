package baremetal

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const (
	minimumVersion = "1.1"
	maximumVersion = "1.115"
	latestMinor    = 115
	versionHeader  = "X-OpenStack-Ironic-API-Version"
)

var versionNumber = regexp.MustCompile(`^\s*([0-9]+)\.([0-9]+)\s*$`)

type microversion struct {
	minor    int
	text     string
	explicit bool
}

// negotiate reads the microversion. The standard header goes before Ironic's.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/base.py
func negotiate(header http.Header) (microversion, error) {
	requested := ""
	for _, value := range strings.Split(strings.Join(header.Values("OpenStack-API-Version"), ","), ",") {
		if service, version, ok := strings.Cut(strings.TrimSpace(value), " "); ok && service == "baremetal" {
			requested = strings.TrimSpace(version)
		}
	}
	legacy := strings.Join(header.Values(versionHeader), ",")
	if requested == "" {
		requested = strings.TrimSpace(legacy)
	}
	switch {
	case requested == "":
		requested = minimumVersion
	case strings.EqualFold(requested, "latest"):
		requested = maximumVersion
	}
	parts := versionNumber.FindStringSubmatch(requested)
	if parts == nil {
		return microversion{}, abort(http.StatusNotAcceptable, "Invalid value for "+versionHeader+" header")
	}
	const supported = "The supported version range is: [" + minimumVersion + ", " + maximumVersion + "]."
	major, majorErr := strconv.Atoi(parts[1])
	minor, minorErr := strconv.Atoi(parts[2])
	if major != 1 || majorErr != nil {
		return microversion{}, abort(http.StatusNotAcceptable, fmt.Sprintf("Mutually exclusive versions requested. "+
			"Version %s.%s requested but not supported by this service. %s", parts[1], parts[2], supported))
	}
	if minor < 1 || minor > latestMinor || minorErr != nil {
		return microversion{}, abort(http.StatusNotAcceptable, fmt.Sprintf("Version %d.%s was requested but the minor "+
			"version is not supported by this service. %s", major, parts[2], supported))
	}
	return microversion{minor: minor, text: strconv.Itoa(minor), explicit: legacy != ""}, nil
}

func versionDocument(base string) map[string]any {
	return map[string]any{
		"id": "v1", "status": "CURRENT", "min_version": minimumVersion, "version": maximumVersion,
		"links": []map[string]any{{"href": base + "/v1/", "rel": "self"}},
	}
}

// versions is the discovery document of the service root.
func (h handler) versions(r *http.Request) map[string]any {
	base := strings.TrimSuffix(h.endpointURL(r, CatalogPath), "/")
	return map[string]any{
		"name": "OpenStack Ironic API",
		"description": "Ironic is an OpenStack project which enables the provision and management of baremetal " +
			"machines.",
		"default_version": versionDocument(base),
		"versions":        []map[string]any{versionDocument(base)},
	}
}

// version1 names the resources of version 1 that SandStack serves.
func (c call) version1() map[string]any {
	document := map[string]any{
		"id": "v1",
		"links": []map[string]any{
			{"href": c.url() + "/v1/", "rel": "self"},
			{
				"href": "https://docs.openstack.org//ironic/latest/contributor//webapi.html",
				"rel":  "describedby", "type": "text/html",
			},
		},
		"media_types": map[string]any{
			"base": "application/json", "type": "application/vnd.openstack.ironic.v1+json",
		},
		"version": versionDocument(c.url()),
	}
	for _, resource := range []struct {
		name  string
		minor int
	}{
		{"nodes", 1}, {"ports", 1}, {"drivers", 1}, {"chassis", 1}, {"portgroups", 23}, {"conductors", 49},
		{"allocations", 52}, {"shards", 82}, {"volume", 32}, {"deploy_templates", 55}, {"runbooks", 92},
		{"inspection_rules", 96},
	} {
		if c.caller.Minor >= resource.minor {
			document[resource.name] = c.links(resource.name, "")
		}
	}
	return document
}
