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

// Cinder answers a TypeError with an unexplained 400.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L606-L608
var errPlacementNotText = errors.New(malformedRequestMessage)

type detailListOptions struct {
	filter           app.ListFilter
	snapshotFilter   app.SnapshotFilter
	backupFilter     app.BackupFilter
	marker           *string
	limit            int
	offset           int
	sort             app.SortOrder
	allTenants       *string
	projectID        *string
	matchNothing     bool
	invalid          bool
	columns          []app.ColumnMatch
	placementNotText bool
	withCount        bool
}

func parseDetailListQuery(rawQuery, resource string, version Version, admin bool) (detailListOptions, error) {
	options := detailListOptions{limit: maxDetailPageLimit, sort: app.SortCreatedAtDescending}
	params := orderedQuery(rawQuery)
	if err := options.applyListControls(params, resource); err != nil {
		return detailListOptions{}, err
	}
	if err := options.applyWithCount(params, version); err != nil {
		return detailListOptions{}, err
	}
	general := generalFilters(params)
	if version.AtLeast(3, 45) {
		general = withoutFirstParam(general, "with_count")
	}
	if !version.AtLeast(3, 31) {
		for _, key := range versionGatedFilters(resource, version) {
			general = withoutFirstParam(general, key)
		}
	}
	var filters []queryParam
	var err error
	if admin {
		if resource == "volume" {
			general = withoutShadowedLiterals(general)
		}
		filters, err = options.selectAdminFilters(general, resource, version)
	} else {
		filters, err = selectListFilters(general, resource, version)
		if resource == "volume" {
			filters = withoutShadowedLiterals(filters)
		}
	}
	if err != nil {
		return detailListOptions{}, err
	}
	values, repeated := effectiveFilterValues(filters, resource, version)
	options.invalid = options.invalid || repeated
	options.matchNothing = options.matchNothing || options.invalid
	switch resource {
	case "volume":
		options.filter, err = applyVolumeFilters(values, version)
		options.filter.ProjectID, options.filter.Columns = options.projectID, options.columns
		options.filter.MatchNothing = options.filter.MatchNothing || options.matchNothing
		options.filter.Invalid = options.filter.Invalid || options.invalid
	case "snapshot":
		options.snapshotFilter, err = applySnapshotFilters(values)
		options.snapshotFilter.ProjectID, options.snapshotFilter.MatchNothing = options.projectID, options.matchNothing
		options.snapshotFilter.Columns = options.columns
		options.snapshotFilter.Invalid = options.invalid || invalidDictionary(values, "metadata")
	case "backup":
		options.backupFilter = applyBackupFilters(values)
		options.backupFilter.ProjectID, options.backupFilter.MatchNothing = options.projectID, options.matchNothing
		options.backupFilter.Columns = options.columns
		options.backupFilter.Invalid = options.invalid
	}
	if err != nil {
		return detailListOptions{}, err
	}
	if err := options.applySort(params, resource, version); err != nil {
		return detailListOptions{}, err
	}
	if options.placementNotText {
		return detailListOptions{}, errPlacementNotText
	}
	return options, nil
}

func writeListQueryFault(w http.ResponseWriter, err error) {
	if errors.Is(err, errRepeatedUnknownFilter) || errors.Is(err, errRepeatedTypeColumn) {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
}

// applyListControls reports a paging error before a sort conflict, except on
// snapshot lists, which read the sort parameters first.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L160-L162
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/snapshots.py#L123-L124
func (options *detailListOptions) applyListControls(params []queryParam, resource string) error {
	first := map[string]string{}
	for _, param := range slices.Backward(params) {
		first[param.key] = param.value
	}
	pagingErr, sortErr := options.applyPaging(first), checkSortParameters(first)
	if resource == "snapshot" && sortErr != nil || pagingErr == nil {
		return sortErr
	}
	return pagingErr
}

func checkSortParameters(first map[string]string) error {
	_, sorted := first["sort"]
	_, keyed := first["sort_key"]
	_, directed := first["sort_dir"]
	if sorted && (keyed || directed) {
		return errors.New(sortParameterConflict)
	}
	return nil
}

func (options *detailListOptions) applyPaging(first map[string]string) error {
	if value, ok := first["limit"]; ok {
		limit, err := parseLimitParam(value)
		if err != nil {
			return err
		}
		options.limit = min(limit, maxDetailPageLimit)
	}
	if marker, ok := first["marker"]; ok {
		options.marker = &marker
	}
	if value, ok := first["offset"]; ok {
		offset, err := parseVolumeListOffset(value)
		if err != nil {
			return err
		}
		options.offset = offset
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

const sortParameterConflict = "The 'sort_key' and 'sort_dir' parameters are deprecated and " +
	"cannot be used with the 'sort' parameter."

func (options *detailListOptions) applySort(params []queryParam, resource string, version Version) error {
	keys, directions := requestedSort(params)
	if index := slices.Index(keys, "name"); index >= 0 && nameSortAllowed(resource, version) {
		keys[index] = "display_name"
	}
	order, err := app.NewSortOrder(keys, directions)
	if err != nil {
		return errors.New("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")
	}
	options.sort = order
	return nil
}

func requestedSort(params []queryParam) ([]string, []string) {
	values := map[string]string{"sort_key": "created_at", "sort_dir": "desc"}
	for _, param := range slices.Backward(params) {
		values[param.key] = param.value
	}
	list, listed := values["sort"]
	if !listed {
		return []string{strings.TrimSpace(values["sort_key"])}, []string{strings.TrimSpace(values["sort_dir"])}
	}
	var keys, directions []string
	for _, item := range strings.Split(strings.TrimSpace(list), ",") {
		key, direction, _ := strings.Cut(item, ":")
		if direction == "" {
			direction = "desc"
		}
		keys = append(keys, strings.TrimSpace(key))
		directions = append(directions, strings.TrimSpace(direction))
	}
	return keys, directions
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
