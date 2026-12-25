package loadbalancer

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const maxPage = 1000

// collection describes how a resource list may be filtered and sorted. Hidden
// fields can be used for that although the response names them differently.
type collection struct {
	fields []string
	hidden func(item body) body
}

// newCollection takes the filterable fields from an empty resource. Lists and
// objects are related rows, not columns, so they cannot be filtered on.
func newCollection(empty body, hidden func(body) body) collection {
	if hidden == nil {
		hidden = func(body) body { return nil }
	}
	fields := []string{"tags"}
	for _, item := range []body{empty, hidden(empty)} {
		for name, value := range item {
			switch value.(type) {
			case []body, []string, map[string]string, body:
				continue
			}
			if name != "tenant_id" {
				fields = append(fields, name)
			}
		}
	}
	return collection{fields: fields, hidden: hidden}
}

func (c collection) within(column, id string) collection {
	return collection{
		fields: append(slices.Clone(c.fields), column),
		hidden: func(body) body { return body{column: id} },
	}
}

func (c collection) value(item body, name string) any {
	if value, found := item[name]; found {
		return value
	}
	return c.hidden(item)[name]
}

type sortKey struct {
	name       string
	descending bool
}

type page struct {
	limit  int
	marker string
	// unlisted is the marker's resource when the list does not hold it.
	unlisted body
	reverse  bool
	sort     []sortKey
	filters  url.Values
	fields   []string
}

var (
	pageArguments = []string{
		"limit", "marker", "sort", "sort_key", "sort_dir", "fields", "page_reverse",
	}
	linkArguments = []string{"limit", "marker", "page_reverse"}
	tagArguments  = []string{"tags", "tags-any", "not-tags", "not-tags-any"}
)

// readPage reads the paging arguments, which Octavia does ahead of the
// controller on every GET.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/common/pagination.py
func readPage(query url.Values) (page, error) {
	read := page{
		limit: maxPage, marker: query.Get("marker"), reverse: query.Get("page_reverse") == "True",
		filters: url.Values{}, fields: query["fields"],
	}
	if query.Has("limit") {
		given := query.Get("limit")
		limit, err := strconv.Atoi(strings.TrimSpace(given))
		switch {
		case given == "infinite" || err == nil && limit < 1:
			read.limit = 0
		case err != nil:
			return page{}, &clientError{message: "Supplied pagination limit '" + given + "' is not valid."}
		default:
			read.limit = min(limit, maxPage)
		}
	}
	keys, err := readSort(query)
	if err != nil {
		return page{}, err
	}
	read.sort = keys
	for name, values := range query {
		if !slices.Contains(pageArguments, name) {
			read.filters[name] = values
		}
	}
	return read, nil
}

func readSort(query url.Values) ([]sortKey, error) {
	keys := []sortKey{}
	seen := make(map[string]bool)
	add := func(name, direction string) error {
		direction = strings.ToLower(direction)
		if direction != "asc" && direction != "desc" {
			return &clientError{message: "Supplied sort direction '" + direction + "' is not valid."}
		}
		// Only the first of repeated keys decides the order.
		if !seen[name] {
			seen[name] = true
			keys = append(keys, sortKey{name: name, descending: direction == "desc"})
		}
		return nil
	}
	if given := query.Get("sort"); given != "" {
		for part := range strings.SplitSeq(given, ",") {
			name, direction, found := strings.Cut(part, ":")
			if !found {
				direction = "asc"
			} else if strings.Contains(direction, ":") {
				return nil, invalidSortKey("['" + strings.Join(strings.Split(part, ":"), "', '") + "']")
			}
			if err := add(name, direction); err != nil {
				return nil, err
			}
		}
		return keys, nil
	}
	if query.Get("sort_key") == "" {
		return keys, nil
	}
	directions := []string{}
	if given := query.Get("sort_dir"); given != "" {
		directions = strings.Split(given, ",")
	}
	for i, name := range strings.Split(query.Get("sort_key"), ",") {
		direction := "asc"
		if i < len(directions) {
			direction = directions[i]
		}
		if err := add(name, direction); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func invalidSortKey(name string) error {
	return &clientError{message: "Supplied sort key '" + name + "' is not valid."}
}

// paginate filters, sorts, and cuts the items and returns the links to the
// neighbouring pages.
func (c collection) paginate(
	r *http.Request, read page, items []body, endpointURL func(*http.Request, string) string,
) ([]body, []body, error) {
	kept, err := c.filter(read.filters, items)
	if err != nil {
		return nil, nil, err
	}
	keys := slices.Clone(read.sort)
	for _, name := range []string{"created_at", "id"} {
		known := slices.Contains(c.fields, name)
		if known && !slices.ContainsFunc(keys, func(key sortKey) bool { return key.name == name }) {
			keys = append(keys, sortKey{name: name})
		}
	}
	for _, key := range keys {
		if key.name == "tags" || !slices.Contains(c.fields, key.name) {
			return nil, nil, invalidSortKey(key.name)
		}
	}
	order := func(a, b body) int {
		for _, key := range keys {
			result := compareValues(c.value(a, key.name), c.value(b, key.name))
			if key.descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		}
		return 0
	}
	slices.SortStableFunc(kept, order)
	if read.marker != "" {
		index := slices.IndexFunc(items, func(item body) bool { return item["id"] == read.marker })
		marker := read.unlisted
		if index >= 0 {
			marker = items[index]
		} else if marker == nil {
			return nil, nil, &clientError{message: "Supplied pagination marker '" + read.marker + "' is not valid."}
		}
		kept = slices.DeleteFunc(kept, func(item body) bool {
			if read.reverse {
				return order(item, marker) >= 0
			}
			return order(item, marker) <= 0
		})
	}
	if read.limit > 0 && len(kept) > read.limit {
		kept = kept[:read.limit]
	}
	return selectFields(kept, read.fields), links(r, read, kept, endpointURL), nil
}

func (c collection) filter(filters url.Values, items []body) ([]body, error) {
	kept := slices.Clone(items)
	for name, values := range filters {
		if slices.Contains(tagArguments, name) && !slices.Contains(c.fields, "tags") {
			// Octavia drops tag filters for resources without tags.
			continue
		}
		if slices.Contains(tagArguments, name) {
			wanted := make(map[string]bool)
			for _, value := range values {
				for tag := range strings.SplitSeq(value, ",") {
					wanted[tag] = true
				}
			}
			kept = slices.DeleteFunc(kept, func(item body) bool {
				return !matchesTags(name, wanted, item["tags"].([]string))
			})
			continue
		}
		if len(values) != 1 || !slices.Contains(c.fields, name) {
			return nil, &clientError{message: "One or more arguments are either duplicate or invalid"}
		}
		kept = slices.DeleteFunc(kept, func(item body) bool {
			return !matchesValue(c.value(item, name), values[0])
		})
	}
	return kept, nil
}

func matchesTags(argument string, wanted map[string]bool, tags []string) bool {
	found := make(map[string]bool)
	for _, tag := range tags {
		if wanted[tag] {
			found[tag] = true
		}
	}
	missing := len(found) < len(wanted)
	switch argument {
	case "tags":
		return !missing
	case "tags-any":
		return len(found) > 0
	case "not-tags":
		return missing
	default:
		return len(found) == 0
	}
}

func matchesValue(value any, wanted string) bool {
	switch actual := value.(type) {
	case nil:
		return false
	case bool:
		return actual == boolFromString(wanted)
	default:
		return fmt.Sprint(actual) == wanted
	}
}

// boolFromString follows oslo.utils bool_from_string without strict checks.
func boolFromString(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	default:
		return false
	}
}

func compareValues(a, b any) int {
	switch first := a.(type) {
	case int:
		if second, ok := b.(int); ok {
			return cmp.Compare(first, second)
		}
	case bool:
		if second, ok := b.(bool); ok && first != second {
			if second {
				return -1
			}
			return 1
		}
	}
	return cmp.Compare(sortText(a), sortText(b))
}

func sortText(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func selectFields(items []body, fields []string) []body {
	if fields == nil {
		return items
	}
	chosenFields := make(map[string]bool, len(fields))
	for _, name := range fields {
		chosenFields[name] = true
	}
	selected := []body{}
	for _, item := range items {
		chosen := body{}
		for name, value := range item {
			if chosenFields[name] {
				chosen[name] = value
			}
		}
		selected = append(selected, chosen)
	}
	return selected
}

func links(
	r *http.Request, read page, items []body, endpointURL func(*http.Request, string) string,
) []body {
	pages := []body{}
	if len(items) == 0 {
		return pages
	}
	limit := "None"
	if read.limit > 0 {
		limit = strconv.Itoa(read.limit)
	}
	var query strings.Builder
	query.WriteString("limit=" + limit)
	for _, given := range webob.QueryParameters(r.URL.RawQuery) {
		if !slices.Contains(linkArguments, given.Name) {
			query.WriteString("&" + quoteArgument(given.Name) + "=" + quoteArgument(given.Value))
		}
	}
	base := endpointURL(r, r.URL.Path) + "?" + query.String()
	if read.marker != "" {
		pages = append(pages, body{
			"rel": "previous", "href": fmt.Sprintf("%s&marker=%s&page_reverse=True", base, pythonString(items[0]["id"])),
		})
	}
	if read.limit == 0 || len(items) >= read.limit {
		pages = append(pages, body{
			"rel": "next", "href": fmt.Sprintf("%s&marker=%s", base, pythonString(items[len(items)-1]["id"])),
		})
	}
	return pages
}

// quoteArgument keeps ':' and ',' readable, as Octavia's links do.
func quoteArgument(value string) string {
	quoted := strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
	return strings.NewReplacer("%3A", ":", "%2C", ",").Replace(quoted)
}
