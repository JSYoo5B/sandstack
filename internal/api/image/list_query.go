package image

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	defaultImagePageLimit = 25
	maxImagePageLimit     = 1000
)

var errImageListParameter = errors.New("the image list query contains an unsupported parameter")

var imageMemberStatuses = map[string]bool{
	domain.MemberPending:  true,
	domain.MemberAccepted: true,
	domain.MemberRejected: true,
	app.MemberStatusAll:   true,
}

// ParseListOptions reads an image list query for a caller that forwards it
// to the Image service.
func ParseListOptions(query url.Values) (app.PageOptions, error) {
	options, err := parseImageListQuery(query)
	return app.PageOptions{
		Filter: options.filter, Marker: options.marker, Limit: options.limit, Sort: options.sort,
	}, err
}

type imageListOptions struct {
	filter app.ListFilter
	marker *string
	limit  int
	sort   app.SortOrder
}

func parseImageListQuery(query url.Values) (imageListOptions, error) {
	options := imageListOptions{limit: defaultImagePageLimit}
	order, err := parseImageSort(query)
	if err != nil {
		return imageListOptions{}, err
	}
	options.sort = order
	if values := query["changes-since"]; len(values) > 0 && values[len(values)-1] != "" {
		return imageListOptions{}, errors.New(`The "changes-since" filter is no longer available on v2.`)
	}
	for field, values := range query {
		if field == "updated_at" || field == "created_at" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image date filters require a value")
			}
			condition, err := parseImageDateFilter(field, values[len(values)-1])
			if err != nil {
				return imageListOptions{}, err
			}
			if field == "created_at" {
				options.filter.CreatedAt = condition
			} else {
				options.filter.UpdatedAt = condition
			}
			continue
		}
		if field == "name" || field == "status" {
			if len(values) == 0 {
				return imageListOptions{}, fmt.Errorf("image %s filter requires a value", field)
			}
			operands, err := parseImageStringFilter(values[len(values)-1])
			if err != nil {
				return imageListOptions{}, err
			}
			if field == "name" {
				options.filter.Names = operands
			} else {
				options.filter.Statuses = operands
			}
			continue
		}
		if field == "owner" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image owner filter requires a value")
			}
			owner := values[len(values)-1]
			options.filter.Owner = &owner
			continue
		}
		if field == "container_format" || field == "disk_format" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image format filters require a value")
			}
			formats, err := parseImageStringFilter(values[len(values)-1])
			if err != nil {
				return imageListOptions{}, err
			}
			if field == "container_format" {
				options.filter.ContainerFormats = formats
			} else {
				options.filter.DiskFormats = formats
			}
			continue
		}
		if field == "protected" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image protection filter requires a value")
			}
			value := values[len(values)-1]
			if value != "true" && value != "false" {
				return imageListOptions{}, fmt.Errorf(
					"Invalid value '%s' for 'protected' filter. Valid values are 'true' or 'false'.", value,
				)
			}
			protected := value == "true"
			options.filter.Protected = &protected
			continue
		}
		if field == "tag" {
			for _, value := range values {
				options.filter.Tags = append(options.filter.Tags, strings.TrimSpace(value))
			}
			continue
		}
		switch field {
		case "sort", "sort_key", "sort_dir":
			if field == "sort" && len(values) > 1 {
				addImagePropertyFilter(&options.filter, field, values[len(values)-1])
			}
			continue
		case "deleted":
			continue
		case "changes-since", "tags", "members", "locations", "properties", "deleted_at":
			return imageListOptions{}, errImageListParameter
		case "id", "limit", "marker", "visibility", "os_hidden", "member_status":
		default:
			if err := addImageAttributeFilter(&options.filter, field, values[len(values)-1]); err != nil {
				return imageListOptions{}, err
			}
			continue
		}
		if len(values) != 1 {
			return imageListOptions{}, errors.New("image list parameters accept one value each")
		}
		value := values[0]
		switch field {
		case "id":
			ids, err := parseImageIDFilter(value)
			if err != nil {
				return imageListOptions{}, err
			}
			options.filter.IDs = ids
			continue
		case "limit":
			limit, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return imageListOptions{}, errors.New("limit param must be an integer")
			}
			if limit < 0 {
				return imageListOptions{}, errors.New("limit param must be positive")
			}
			options.limit = min(limit, maxImagePageLimit)
			continue
		case "marker":
			options.marker = &value
			continue
		case "visibility":
			if value != app.VisibilityAll && !imageVisibilities[value] {
				return imageListOptions{}, errors.New("invalid visibility value: " + value)
			}
			options.filter.Visibility = &value
			continue
		case "os_hidden":
			hidden := strings.ToLower(value)
			if hidden != "true" && hidden != "false" {
				return imageListOptions{}, fmt.Errorf(
					"Invalid value '%s' for 'os_hidden' filter. Valid values are 'true' or 'false'.", hidden,
				)
			}
			options.filter.Hidden = hidden == "true"
			continue
		case "member_status":
			if !imageMemberStatuses[value] {
				return imageListOptions{}, errors.New("invalid status: " + value)
			}
			options.filter.MemberStatus = value
		}
	}
	return options, nil
}
