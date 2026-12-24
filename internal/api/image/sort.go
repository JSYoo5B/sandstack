package image

import (
	"errors"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var glanceSortKeys = map[string]app.SortField{
	"name": app.SortByName, "status": app.SortByStatus, "container_format": app.SortByContainerFormat,
	"disk_format": app.SortByDiskFormat, "size": app.SortBySize, "id": app.SortByID,
	"created_at": app.SortByCreatedAt, "updated_at": app.SortByUpdatedAt,
}

func trimImageSortValue(value string) string {
	return pythontext.TrimSpace(value)
}

func parseImageSortKey(value string) (app.SortField, error) {
	key := trimImageSortValue(value)
	field, ok := glanceSortKeys[key]
	if !ok {
		return 0, errors.New("Invalid sort key: " + key + ". It must be one of the following: " +
			"name, status, container_format, disk_format, size, id, created_at, updated_at.")
	}
	return field, nil
}

func parseImageSortDirection(value string) (bool, error) {
	direction := trimImageSortValue(value)
	if direction != "asc" && direction != "desc" {
		return false, errors.New("Invalid sort direction: " + direction)
	}
	return direction == "desc", nil
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1832-L1887
func parseImageSort(query url.Values) (app.SortOrder, error) {
	var fields []app.SortField
	var descending []bool
	if expressions, ok := query["sort"]; ok {
		_, hasKey := query["sort_key"]
		_, hasDirection := query["sort_dir"]
		if hasKey || hasDirection {
			return nil, errors.New("Old and new sorting syntax cannot be combined")
		}
		for _, expression := range strings.Split(trimImageSortValue(expressions[0]), ",") {
			key, direction, _ := strings.Cut(expression, ":")
			if direction == "" {
				direction = "desc"
			}
			field, err := parseImageSortKey(key)
			if err != nil {
				return nil, err
			}
			desc, err := parseImageSortDirection(direction)
			if err != nil {
				return nil, err
			}
			fields, descending = append(fields, field), append(descending, desc)
		}
	} else {
		for _, value := range query["sort_key"] {
			field, err := parseImageSortKey(value)
			if err != nil {
				return nil, err
			}
			fields = append(fields, field)
		}
		for _, value := range query["sort_dir"] {
			desc, err := parseImageSortDirection(value)
			if err != nil {
				return nil, err
			}
			descending = append(descending, desc)
		}
		if len(descending) > 1 && len(descending) != len(fields) {
			return nil, errors.New("Number of sort dirs does not match the number of sort keys")
		}
	}
	return composeImageSort(fields, descending), nil
}

// composeImageSort appends the unique tie keys. A sole direction also applies
// to every key and tie key.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L672-L733
func composeImageSort(fields []app.SortField, descending []bool) app.SortOrder {
	if len(fields) == 0 {
		fields = []app.SortField{app.SortByCreatedAt}
	}
	fallback := true
	if len(descending) == 1 {
		fallback = descending[0]
	}
	order := app.SortOrder{}
	seen := make(map[app.SortField]bool)
	for i, field := range fields {
		// Only the first of repeated keys decides the order.
		if seen[field] {
			continue
		}
		seen[field] = true
		desc := fallback
		if len(descending) > 1 {
			desc = descending[i]
		}
		order = append(order, app.SortKey{Field: field, Descending: desc})
	}
	for _, field := range []app.SortField{app.SortByCreatedAt, app.SortByID} {
		if !seen[field] {
			order = append(order, app.SortKey{Field: field, Descending: fallback})
		}
	}
	return order
}
