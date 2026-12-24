package volume

import (
	"errors"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

var transferColumns = []string{
	"id", "volume_id", "display_name", "salt", "crypt_hash", "expires_at", "no_snapshots",
	"source_project_id", "destination_project_id", "accepted",
	"created_at", "updated_at", "deleted_at", "deleted",
}

var transferFilterColumns = []string{
	"id", "volume_id", "display_name", "source_project_id", "destination_project_id",
	"expires_at", "updated_at", "deleted_at",
}

type transferListQuery struct {
	options    app.TransferListOptions
	pageLimit  int
	pageOffset int
}

func parseTransferListQuery(rawQuery string, paged bool) (transferListQuery, error) {
	params := orderedQuery(rawQuery)
	query := transferListQuery{pageLimit: maxDetailPageLimit}
	if value, ok := firstQueryValue(params, "limit"); ok {
		limit, err := parseLimitParam(value)
		if err != nil {
			return transferListQuery{}, err
		}
		query.pageLimit = min(limit, maxDetailPageLimit)
	}
	if value, ok := firstQueryValue(params, "offset"); ok {
		offset, err := parseVolumeListOffset(value)
		if err != nil {
			return transferListQuery{}, err
		}
		query.pageOffset = offset
	}

	options := app.TransferListOptions{SortKeys: []string{"created_at", "id"}, SortDirs: []string{"asc", "asc"}}
	if paged {
		options.Limit, options.Offset = &query.pageLimit, query.pageOffset
		if marker, ok := firstQueryValue(params, "marker"); ok {
			options.Marker = &marker
		}
		keys, dirs, fault := messageSortParams(params)
		if fault != nil {
			return transferListQuery{}, errors.New(fault.message)
		}
		options.SortKeys, options.SortDirs = keys, dirs
		for _, key := range []string{"limit", "marker", "offset"} {
			params = withoutFirstParam(params, key)
		}
		if _, ok := firstQueryValue(params, "sort"); ok {
			params = withoutFirstParam(params, "sort")
		} else {
			params = withoutFirstParam(withoutFirstParam(params, "sort_key"), "sort_dir")
		}
	}

	if value, ok := firstQueryValue(params, "all_tenants"); ok {
		options.AllProjects = slices.Contains(trueStrings, strings.ToLower(strings.TrimSpace(value)))
	}
	filters := withoutFirstParam(params, "all_tenants")
	name, hasName := firstQueryValue(filters, "name")
	filters = withoutFirstParam(filters, "name")
	values := map[string]string{}
	for _, param := range filters {
		values[param.key] = param.value
	}
	if hasName {
		values["display_name"] = name
	}
	options.Project = values["project_id"]
	delete(values, "project_id")
	options.Filters = map[string]string{}
	for key, value := range values {
		if !slices.Contains(transferColumns, strings.TrimRight(key, "~")) {
			options.MatchNothing = true
		}
		if slices.Contains(transferFilterColumns, key) {
			options.Filters[key] = value
		}
	}
	query.options = options
	return query, nil
}

func firstQueryValue(params []queryParam, key string) (string, bool) {
	index := slices.IndexFunc(params, func(param queryParam) bool { return param.key == key })
	if index < 0 {
		return "", false
	}
	return params[index].value, true
}
