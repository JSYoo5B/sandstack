package volume

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

type resourceFilter struct {
	resource string
	filters  []string
}

var resourceFilters = []resourceFilter{
	{resource: "volume", filters: []string{
		"name", "status", "metadata", "bootable", "migration_status", "availability_zone",
		"group_id", "size", "created_at", "updated_at", "consumes_quota",
	}},
	{resource: "backup", filters: []string{"name", "status", "volume_id"}},
	{resource: "snapshot", filters: []string{
		"name", "status", "volume_id", "metadata", "availability_zone", "consumes_quota",
	}},
	{resource: "group", filters: []string{"name"}},
	{resource: "group_snapshot", filters: []string{"name", "status", "group_id"}},
	{resource: "attachment", filters: []string{"volume_id", "status", "instance_id", "attach_status"}},
	{resource: "message", filters: []string{
		"resource_uuid", "resource_type", "event_id", "request_id", "message_level",
	}},
	{resource: "pool", filters: []string{"name", "volume_type"}},
	{resource: "volume_type", filters: []string{"is_public", "extra_specs"}},
}

var listControlKeys = []string{"marker", "limit", "offset", "sort", "sort_key", "sort_dir"}

type queryParam struct {
	key   string
	value string
}

func enabledResourceFilters(resource string) []string {
	for _, entry := range resourceFilters {
		if entry.resource == resource {
			return entry.filters
		}
	}
	return nil
}

func orderedQuery(rawQuery string) []queryParam {
	var params []queryParam
	for _, field := range strings.Split(rawQuery, "&") {
		if field == "" {
			continue
		}
		key, value, _ := strings.Cut(field, "=")
		params = append(params, queryParam{key: unquoteQuery(key), value: unquoteQuery(value)})
	}
	return params
}

func unquoteQuery(text string) string {
	text = strings.ReplaceAll(text, "+", " ")
	var decoded strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if value, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil {
				decoded.WriteByte(byte(value))
				i += 2
				continue
			}
		}
		decoded.WriteByte(text[i])
	}
	return decoded.String()
}

func generalFilters(params []queryParam) []queryParam {
	filters := slices.Clone(params)
	for _, key := range listControlKeys {
		filters = withoutFirstParam(filters, key)
	}
	return filters
}

func rejectInvalidFilters(filters []queryParam, resource string) ([]queryParam, error) {
	for _, param := range filters {
		if !isASCII(param.key) {
			return nil, errors.New("Filter keys can only contain ASCII characters.")
		}
	}
	configured := enabledResourceFilters(resource)
	var invalid []string
	for _, param := range filters {
		if !slices.Contains(configured, param.key) {
			invalid = append(invalid, param.key)
		}
	}
	if index := slices.Index(invalid, "all_tenants"); index >= 0 {
		invalid = slices.Delete(invalid, index, index+1)
		filters = withoutFirstParam(filters, "all_tenants")
	}
	if len(invalid) > 0 {
		return nil, errors.New("Invalid filters " + strings.Join(invalid, ",") + " are found in query options.")
	}
	return filters, nil
}

// checkFilterKeys applies the configured filter list to a project member. An
// administrator may send any ASCII key.
func checkFilterKeys(filters []queryParam, resource string, admin bool) ([]queryParam, error) {
	if !admin || slices.ContainsFunc(filters, func(param queryParam) bool { return !isASCII(param.key) }) {
		return rejectInvalidFilters(filters, resource)
	}
	return filters, nil
}

func withoutFirstParam(params []queryParam, key string) []queryParam {
	index := slices.IndexFunc(params, func(param queryParam) bool { return param.key == key })
	if index < 0 {
		return params
	}
	return slices.Delete(slices.Clone(params), index, index+1)
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}
