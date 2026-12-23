package identity

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type PageRequest struct {
	Marker string
	Limit  string
}

type ListPage struct {
	Limit     *int
	Truncated bool
}

func parseListLimit(text string) (*int, error) {
	if text == "" {
		return nil, nil
	}
	limit, err := strconv.Atoi(pythontext.TrimSpace(text))
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, ErrUnexpected
	}
	if limit < 0 {
		return nil, ErrUnexpected
	}
	limit = min(limit, MaxListLimit)
	return &limit, nil
}

// The API accepts any integer and leaves a negative one to the driver. A limit
// of -1 on an unfiltered list reaches the database as zero, so it succeeds;
// other negative SQL limits are refused by the database.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/driver_hints.py#L40-L69
func parseDriverListLimit(text string, filtered bool) (*int, error) {
	if value, negative := negativeListLimit(text); negative && value == -1 && !filtered {
		return &value, nil
	}
	return parseListLimit(text)
}

func negativeListLimit(text string) (int, bool) {
	value, err := strconv.Atoi(pythontext.TrimSpace(text))
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return value, value < 0
}

// SQL drivers sort by ID, resume after the marker, and flag a full page.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/backends/sql.py#L68-L115
func driverPage[T any](records []T, id func(T) string, marker string, limit *int) ([]T, ListPage) {
	slices.SortFunc(records, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	if marker != "" {
		records = slices.DeleteFunc(records, func(record T) bool { return id(record) <= marker })
	}
	size := MaxListLimit
	if limit != nil && *limit > 0 {
		size = *limit
	}
	records = records[:min(size, len(records))]
	if limit != nil && *limit < 0 {
		records = records[:max(len(records)+*limit, 0)]
	}
	return records, ListPage{Limit: limit, Truncated: limit != nil && len(records) >= *limit}
}

func (s *Service) checkProjectMarker(marker string) error {
	if marker == "" {
		return nil
	}
	if _, found := s.resources.GetProject(marker); !found {
		return MarkerNotFoundError{Marker: marker}
	}
	return nil
}

// Drivers that ignore the marker only cut a filtered list to the limit. A
// negative limit that reaches the controller drops that many from the end.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L972-L1004
func cutPage[T any](records []T, limit *int) ([]T, ListPage) {
	page := ListPage{Limit: limit}
	if limit != nil && len(records) > *limit {
		size := *limit
		if size < 0 {
			size = max(len(records)+size, 0)
		}
		records, page.Truncated = records[:size], true
	}
	return records, page
}

func limitPage[T any](records []T, text string) ([]T, ListPage, error) {
	limit, err := parseListLimit(text)
	if err != nil {
		return nil, ListPage{}, err
	}
	records, page := cutPage(records, limit)
	return records, page, nil
}

// Lists whose driver never applies the limit slice it in the controller.
func controllerLimitPage[T any](records []T, text string) ([]T, ListPage, error) {
	if value, negative := negativeListLimit(text); negative {
		records, page := cutPage(records, &value)
		page.Truncated = true
		return records, page, nil
	}
	return limitPage(records, text)
}

// Lists cut by a truncating SQL driver come back empty at a limit of -1.
func sqlLimitPage[T any](records []T, text string, filtered bool) ([]T, ListPage, error) {
	limit, err := parseDriverListLimit(text, filtered)
	if err != nil {
		return nil, ListPage{}, err
	}
	if limit != nil && *limit < 0 {
		return records[:0], ListPage{Limit: limit, Truncated: true}, nil
	}
	records, page := cutPage(records, limit)
	return records, page, nil
}
