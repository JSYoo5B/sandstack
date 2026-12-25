package volume

import (
	"errors"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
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
		if options.allTenants != nil && resource != "volume" {
			options.invalid = true
			continue
		}
		value := param.value
		options.allTenants = &value
	}
	if version.AtLeast(3, 31) {
		for _, param := range selected {
			if !isASCII(param.key) {
				return nil, errors.New("Filter keys can only contain ASCII characters.")
			}
		}
	}
	if resource == "volume" {
		selected = options.selectPlacementFilters(selected)
	}
	known := slices.Concat(enabledResourceFilters(resource), legacyListFilters(resource))
	if resource == "volume" {
		known = append(known, glanceMetadataFilter)
	}
	var kept []queryParam
	for _, param := range selected {
		switch {
		case slices.Contains(known, param.key):
			kept = append(kept, param)
		case param.key == "project_id":
			value := param.value
			options.projectID = &value
		case options.selectColumnFilter(param, resource, version):
		default:
			options.invalid = true
		}
	}
	return kept, nil
}

// selectPlacementFilters reads host and cluster_name, which Cinder compares as
// text and skips when they are false in Python.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L699-L742
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3075-L3083
func (options *detailListOptions) selectPlacementFilters(filters []queryParam) []queryParam {
	var kept []queryParam
	values := map[string][]string{}
	evaluated := map[string]filterLiteral{}
	for _, param := range filters {
		if param.key != "host" && param.key != "cluster_name" {
			kept = append(kept, param)
			continue
		}
		values[param.key] = append(values[param.key], param.value)
		if literal := evalFilterLiteral(param.value); literal.kind != literalText || literal.text != param.value {
			evaluated[param.key] = literal
		}
	}
	for key, all := range values {
		if literal, ok := evaluated[key]; ok {
			switch {
			case literal.falsy():
				continue
			case literal.kind != literalText:
				options.placementNotText = true
				continue
			}
			all = []string{literal.text}
		}
		options.selectPlacement(key, all)
	}
	return kept
}

func (options *detailListOptions) selectPlacement(key string, values []string) {
	first, rest := values[0], values[1:]
	if key == "cluster_name" {
		options.matchNothing = options.matchNothing || first != "" || len(rest) > 0
		return
	}
	if first != "" {
		options.columns = append(options.columns, app.ColumnMatch{Column: key, Value: first, Host: true})
	}
	if len(rest) > 0 {
		options.columns = append(options.columns, app.ColumnMatch{Column: key, Value: rest[len(rest)-1]})
	}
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

func (options *detailListOptions) scopeToProjects(resource string, allProjects bool) {
	if allProjects {
		return
	}
	options.filter.ProjectID, options.snapshotFilter.ProjectID, options.backupFilter.ProjectID = nil, nil, nil
	if resource == "volume" && options.allTenants != nil {
		options.filter.MatchNothing, options.filter.Invalid = true, true
	}
}

func (options detailListOptions) countsNothing(allProjects bool) bool {
	return options.allTenants != nil && !allProjects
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
