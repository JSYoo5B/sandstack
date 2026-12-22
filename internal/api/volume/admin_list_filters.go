package volume

import (
	"errors"
	"slices"
	"strings"
)

// selectAdminFilters keeps every filter an admin sends, as Cinder skips its
// filter allowlist for an admin context. all_tenants selects the projects.
// project_id matches the owning project; any other key outside the modeled
// filters names a database column SandStack does not model and matches nothing.
func (options *detailListOptions) selectAdminFilters(
	filters []queryParam, resource string, version Version,
) ([]queryParam, error) {
	var selected []queryParam
	for _, param := range filters {
		if param.key != "all_tenants" {
			selected = append(selected, param)
			continue
		}
		if value := param.value; options.allTenants == nil || resource == "volume" {
			options.allTenants = &value
		}
	}
	if version.AtLeast(3, 31) {
		for _, param := range selected {
			if !isASCII(param.key) {
				return nil, errors.New("Filter keys can only contain ASCII characters.")
			}
		}
	}
	known := slices.Concat(enabledResourceFilters(resource), legacyListFilters(resource, Version{Major: 3, Minor: 65}))
	if resource == "volume" {
		known = append(known, glanceMetadataFilter)
	}
	var gated []string
	if !version.AtLeast(3, 31) {
		gated = versionGatedFilters(resource, version)
	}
	var kept []queryParam
	for _, param := range selected {
		switch {
		case slices.Contains(gated, param.key):
		case slices.Contains(known, param.key):
			kept = append(kept, param)
		case param.key == "project_id":
			value := param.value
			options.projectID = &value
		case options.selectColumnFilter(param, resource, version):
		default:
			options.matchNothing = true
		}
	}
	return kept, nil
}

// allProjects interprets all_tenants as each Cinder list API does.
func (options detailListOptions) allProjects(resource string) (bool, error) {
	if options.allTenants == nil {
		return false, nil
	}
	value := *options.allTenants
	switch resource {
	case "snapshot":
		return slices.Contains(trueStrings, strings.ToLower(strings.TrimSpace(value))), nil
	case "backup":
		parsed, valid := parseBoolString(strings.ToLower(value))
		if !valid {
			return false, errors.New("all_tenants must be a boolean, got '" + value + "'.")
		}
		return parsed, nil
	}
	parsed, valid := parseBoolString(strings.ToLower(value))
	if !valid {
		return false, errors.New("Value '" + value + "' for 'all_tenants' is not a boolean.")
	}
	return parsed, nil
}

func versionGatedFilters(resource string, version Version) []string {
	var added []versionedFilter
	switch resource {
	case "volume":
		added = volumeFiltersAddedLater
	case "snapshot":
		added = snapshotFiltersAddedLater
	}
	var gated []string
	for _, filter := range added {
		if !version.AtLeast(filter.before.Major, filter.before.Minor) {
			gated = append(gated, filter.key)
		}
	}
	return gated
}
