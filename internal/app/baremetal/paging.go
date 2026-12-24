package baremetal

import (
	"cmp"
	"encoding/json"
	"math/big"
	"slices"
	"strings"
)

// Page is the sorting and paging of a list request.
type Page struct {
	Marker  string
	Limit   *big.Int
	SortKey string
	SortDir string
}

func (p Page) validate(refusedKeys, knownKeys []string) (int, error) {
	limit := MaximumLimit
	if p.Limit != nil {
		if p.Limit.Sign() <= 0 {
			return 0, invalid("Limit must be positive")
		}
		if p.Limit.IsInt64() && p.Limit.Int64() < MaximumLimit {
			limit = int(p.Limit.Int64())
		}
	}
	if p.SortDir != "asc" && p.SortDir != "desc" {
		return 0, invalid("Invalid sort direction: %s. Acceptable values are 'asc' or 'desc'", p.SortDir)
	}
	if slices.Contains(refusedKeys, p.SortKey) {
		return 0, invalid("The sort_key value %s is an invalid field for sorting", p.SortKey)
	}
	if !slices.Contains(knownKeys, p.SortKey) {
		return 0, invalid(`The sort_key value "%s" is an invalid field for sorting`, p.SortKey)
	}
	return limit, nil
}

// paginate sorts items that arrive in ID order, which stays the second sort key,
// and cuts the page after the marker. A caller adds the item of the marker even if
// its filter leaves it out, since a page follows the position of the marker.
func paginate[T any](items []T, page Page, limit int, uuid func(T) string, key func(T) any) []T {
	if page.SortDir == "desc" {
		slices.Reverse(items)
	}
	slices.SortStableFunc(items, func(a, b T) int {
		order := compareValues(key(a), key(b))
		if page.SortDir == "desc" {
			return -order
		}
		return order
	})
	if page.Marker != "" {
		start := slices.IndexFunc(items, func(item T) bool { return uuid(item) == page.Marker })
		items = items[start+1:]
	}
	return items[:min(limit, len(items))]
}

func compareValues(a, b any) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	switch a := a.(type) {
	case int:
		b, _ := b.(int)
		return cmp.Compare(a, b)
	case bool:
		b, _ := b.(bool)
		return cmp.Compare(boolRank(a), boolRank(b))
	case string:
		b, _ := b.(string)
		return strings.Compare(a, b)
	case json.Number:
		return strings.Compare(a.String(), pythonString(b))
	default:
		return 0
	}
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

// Check refuses a page that no list accepts.
func (p Page) Check(refusedKeys, knownKeys []string) error {
	_, err := p.validate(refusedKeys, knownKeys)
	return err
}
