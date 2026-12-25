package identity

import (
	"errors"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	errMalformedEndpoint = errors.New("endpoint URL is malformed")
	errOmittedEndpoint   = errors.New("endpoint URL needs an absent substitution")

	endpointSubstitutions = []string{"tenant_id", "project_id", "user_id", "compute_host", "public_endpoint"}
)

// formatEndpointURL applies Python's % operator to a catalog URL.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/utils.py#L418-L460
func formatEndpointURL(url string, values map[string]any, optional []string) (string, error) {
	formatted, err := pythontext.FormatMapping(strings.ReplaceAll(url, "$(", "%("), func(key string) (any, error) {
		if !slices.Contains(endpointSubstitutions, key) {
			return nil, errMalformedEndpoint
		}
		value, known := values[key]
		if !known && slices.Contains(optional, key) {
			return nil, errOmittedEndpoint
		}
		if !known {
			return nil, errMalformedEndpoint
		}
		return value, nil
	})
	if err != nil && !errors.Is(err, errOmittedEndpoint) {
		return "", errMalformedEndpoint
	}
	return formatted, err
}
