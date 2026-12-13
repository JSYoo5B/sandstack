package volume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const maxDetailPageLimit = 1000

type detailListOptions struct {
	filter         app.ListFilter
	snapshotFilter app.SnapshotFilter
	backupFilter   app.BackupFilter
	marker         *string
	limit          int
	offset         int
	sort           app.SortOrder
	allTenants     *string
	projectID      *string
	matchNothing   bool
	withCount      bool
}

func parseDetailListQuery(rawQuery, resource string, version Version, admin bool) (detailListOptions, error) {
	options := detailListOptions{limit: maxDetailPageLimit, sort: app.SortCreatedAtDescending}
	params := orderedQuery(rawQuery)
	if err := options.applyListControls(params, resource, version); err != nil {
		return detailListOptions{}, err
	}
	if err := options.applyWithCount(params, version); err != nil {
		return detailListOptions{}, err
	}
	general := generalFilters(params)
	if version.AtLeast(3, 45) {
		general = withoutFirstParam(general, "with_count")
	}
	var filters []queryParam
	var err error
	if admin {
		filters, err = options.selectAdminFilters(general, resource, version)
	} else {
		filters, err = selectListFilters(general, resource, version)
	}
	if err != nil {
		return detailListOptions{}, err
	}
	values, err := singleFilterValues(filters, resource)
	if err != nil {
		return detailListOptions{}, err
	}
	switch resource {
	case "volume":
		options.filter, err = applyVolumeFilters(values, version)
		options.filter.ProjectID = options.projectID
		options.filter.MatchNothing = options.filter.MatchNothing || options.matchNothing
	case "snapshot":
		options.snapshotFilter, err = applySnapshotFilters(values)
		options.snapshotFilter.ProjectID, options.snapshotFilter.MatchNothing = options.projectID, options.matchNothing
	case "backup":
		options.backupFilter = applyBackupFilters(values)
		options.backupFilter.ProjectID, options.backupFilter.MatchNothing = options.projectID, options.matchNothing
	}
	if err != nil {
		return detailListOptions{}, err
	}
	return options, nil
}

func (options *detailListOptions) applyListControls(params []queryParam, resource string, version Version) error {
	seen := map[string]bool{}
	for _, param := range params {
		if !slices.Contains(listControlKeys, param.key) {
			continue
		}
		if seen[param.key] {
			return errors.New(resource + " list parameters accept one value each")
		}
		seen[param.key] = true
		value := param.value
		switch param.key {
		case "marker":
			options.marker = &value
		case "limit":
			limit, err := parseLimitParam(value)
			if err != nil {
				return err
			}
			options.limit = min(limit, maxDetailPageLimit)
		case "offset":
			offset, err := parseVolumeListOffset(value)
			if err != nil {
				return err
			}
			options.offset = offset
		case "sort":
			sort, err := parseListSort(value, resource, version)
			if err != nil {
				return err
			}
			options.sort = sort
		default:
			return errors.New("the " + resource + " list query contains an unsupported parameter")
		}
	}
	return nil
}

func (options *detailListOptions) applyWithCount(params []queryParam, version Version) error {
	if !version.AtLeast(3, 45) {
		return nil
	}
	for _, param := range slices.Backward(params) {
		if param.key != "with_count" {
			continue
		}
		parsed, valid := parseBoolString(strings.ToLower(param.value))
		if !valid {
			return errors.New("Value '" + param.value + "' for 'with_count' is not a boolean.")
		}
		options.withCount = parsed
		return nil
	}
	return nil
}

func parseListSort(value, resource string, version Version) (app.SortOrder, error) {
	switch value {
	case "created_at:desc":
		return app.SortCreatedAtDescending, nil
	case "created_at:asc":
		return app.SortCreatedAtAscending, nil
	case "id:asc":
		return app.SortIDAscending, nil
	case "name:asc", "name:desc":
		if !nameSortAllowed(resource, version) {
			return 0, errors.New("Invalid input received: Invalid sort key")
		}
		if value == "name:asc" {
			return app.SortNameAscending, nil
		}
		return app.SortNameDescending, nil
	}
	key, _, _ := strings.Cut(value, ":")
	if !slices.Contains(cinderSortColumns, strings.TrimSpace(key)) {
		return 0, errors.New("Invalid input received: Invalid sort key")
	}
	if nameSortAllowed(resource, version) {
		return 0, errors.New("the " + resource + " list supports id:asc, created_at:asc, created_at:desc, name:asc, or name:desc sorting")
	}
	return 0, errors.New("the " + resource + " list supports id:asc, created_at:asc, or created_at:desc sorting")
}

func nameSortAllowed(resource string, version Version) bool {
	switch resource {
	case "snapshot":
		return version.AtLeast(3, 30)
	case "backup":
		return version.AtLeast(3, 37)
	default:
		return true
	}
}

func (h handler) detailListLinks(r *http.Request, query url.Values, path, nextMarker string) []volumeLink {
	if nextMarker == "" {
		return nil
	}
	query.Set("marker", nextMarker)
	return []volumeLink{{Rel: "next", Href: h.endpointURL(r, path) + "?" + query.Encode()}}
}

var cinderSortColumns = []string{
	"id", "created_at", "updated_at", "deleted_at", "name", "display_name", "description",
	"display_description", "size", "volume_size", "status", "availability_zone", "bootable",
	"volume_type_id", "volume_id", "user_id", "project_id", "progress",
}

func parseLimitParam(value string) (int, error) {
	canonical, valid := integers.Parse(value)
	if !valid {
		return 0, errors.New("limit param must be an integer")
	}
	if strings.HasPrefix(canonical, "-") {
		return 0, errors.New("limit param must be positive")
	}
	limit, err := strconv.Atoi(canonical)
	if err != nil {
		return maxDetailPageLimit, nil
	}
	return limit, nil
}
