package image

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	defaultImagePageLimit = 25
	maxImagePageLimit     = 1000
)

var imageMemberStatuses = map[string]bool{
	domain.MemberPending:  true,
	domain.MemberAccepted: true,
	domain.MemberRejected: true,
	app.MemberStatusAll:   true,
}

// ParseListOptions reads an image list query for a caller that forwards it
// to the Image service.
func ParseListOptions(query url.Values) (app.PageOptions, error) {
	params := imageListParams{keys: slices.Sorted(maps.Keys(query)), values: query}
	options, err := parseImageListRequest(params)
	if err == nil {
		err = addImageListConditions(&options.filter, params)
	}
	return app.PageOptions{
		Filter: options.filter, Marker: options.marker, Limit: options.limit, Sort: options.sort,
	}, err
}

// imageListParams keeps the query keys in their order of first appearance.
type imageListParams struct {
	keys   []string
	values url.Values
}

// readImageListParams splits a query the way WebOb does, which refuses nothing.
func readImageListParams(raw string) imageListParams {
	params := imageListParams{values: url.Values{}}
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		key, value = unquoteImageQuery(key), unquoteImageQuery(value)
		if _, seen := params.values[key]; !seen {
			params.keys = append(params.keys, key)
		}
		params.values.Add(key, value)
	}
	return params
}

func unquoteImageQuery(value string) string {
	value = strings.ReplaceAll(value, "+", " ")
	var decoded strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) {
			if octet, err := strconv.ParseUint(value[i+1:i+3], 16, 8); err == nil {
				decoded.WriteByte(byte(octet))
				i += 2
				continue
			}
		}
		decoded.WriteByte(value[i])
	}
	return decoded.String()
}

func (p imageListParams) last(key string) (string, bool) {
	values := p.values[key]
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

type imageListOptions struct {
	filter app.ListFilter
	marker *string
	limit  int
	sort   app.SortOrder
}

// parseImageListRequest applies the checks Glance makes before it asks for
// images, in its order. limit, marker and member_status read their first value.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1889-L1922
func parseImageListRequest(params imageListParams) (imageListOptions, error) {
	options := imageListOptions{limit: defaultImagePageLimit}
	visibility, filtered := params.last("visibility")
	if visibility != "" && visibility != app.VisibilityAll && !imageVisibilities[visibility] {
		return options, errors.New("Invalid visibility value: " + visibility)
	}
	if filtered {
		// A repeated filter must match both its first and its last value.
		if first := params.values.Get("visibility"); len(params.values["visibility"]) > 1 &&
			(visibility == app.VisibilityAll || (first != app.VisibilityAll && first != visibility)) {
			visibility = ""
		}
		options.filter.Visibility = &visibility
	}
	if since, _ := params.last("changes-since"); since != "" {
		return options, errors.New(`The "changes-since" filter is no longer available on v2.`)
	}
	if params.values.Has("member_status") {
		status := params.values.Get("member_status")
		if !imageMemberStatuses[status] {
			return options, errors.New("Invalid status: " + status)
		}
		options.filter.MemberStatus = status
	}
	if params.values.Has("limit") {
		text, ok := integers.Parse(params.values.Get("limit"))
		if !ok {
			return options, errors.New("limit param must be an integer")
		}
		limit, ok := new(big.Int).SetString(text, 10)
		if !ok {
			return options, errors.New("limit param must be an integer")
		}
		if limit.Sign() < 0 {
			return options, errors.New("limit param must be positive")
		}
		options.limit = maxImagePageLimit
		if limit.Cmp(big.NewInt(maxImagePageLimit)) < 0 {
			options.limit = int(limit.Int64())
		}
	}
	if params.values.Has("marker") {
		marker := params.values.Get("marker")
		options.marker = &marker
	}
	order, err := parseImageSort(params.values)
	if err != nil {
		return options, err
	}
	options.sort = order
	if hidden, ok := params.last("os_hidden"); ok {
		hidden = strings.ToLower(hidden)
		if hidden != "true" && hidden != "false" {
			return options, fmt.Errorf(
				"Invalid value '%s' for 'os_hidden' filter. Valid values are 'true' or 'false'.", hidden,
			)
		}
		options.filter.Hidden = hidden == "true"
	}
	if value, ok := params.last("protected"); ok {
		if value != "true" && value != "false" {
			return options, fmt.Errorf(
				"Invalid value '%s' for 'protected' filter. Valid values are 'true' or 'false'.", value,
			)
		}
		protected := value == "true"
		options.filter.Protected = &protected
	}
	return options, nil
}

// addImageListConditions reads the filters the database layer evaluates, after
// authorization. errImageServer marks a query that Glance fails to evaluate.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L467-L585
func addImageListConditions(filter *app.ListFilter, params imageListParams) error {
	for _, tag := range params.values["tag"] {
		filter.Tags = append(filter.Tags, strings.TrimSpace(tag))
	}
	nothing := false
	for _, key := range params.keys {
		values := params.values[key]
		value := values[len(values)-1]
		// A repeated hash filter must match both its first and its last value.
		if (key == "checksum" || key == "os_hash_value") && values[0] != value {
			nothing = true
		}
		switch key {
		case "visibility", "os_hidden", "protected", "sort_key", "sort_dir", "tag", "deleted":
		case "limit", "marker", "member_status", "sort":
			if len(values) > 1 {
				addImagePropertyFilter(filter, key, value)
			}
		case "tags":
			if params.values.Has("tag") {
				continue
			}
			if len(values) > 1 {
				return errImageServer
			}
			for _, tag := range value {
				filter.Tags = append(filter.Tags, string(tag))
			}
		case "changes-since", "members", "locations", "properties":
			return errImageServer
		case "deleted_at":
			nothing = true
		case "created_at", "updated_at":
			condition, err := parseImageDateFilter(key, value)
			if err != nil {
				return err
			}
			if key == "created_at" {
				filter.CreatedAt = condition
			} else {
				filter.UpdatedAt = condition
			}
		case "name", "status", "id", "container_format", "disk_format":
			operands, err := parseImageStringFilter(value)
			if err != nil {
				return err
			}
			switch key {
			case "name":
				filter.Names = operands
			case "status":
				filter.Statuses = operands
			case "id":
				filter.IDs = operands
			case "container_format":
				filter.ContainerFormats = operands
			case "disk_format":
				filter.DiskFormats = operands
			}
		case "owner":
			filter.Owner = &value
		default:
			if err := addImageAttributeFilter(filter, key, value); err != nil {
				return err
			}
		}
	}
	if nothing {
		filter.IDs = map[string]struct{}{}
	}
	return nil
}
