package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var transferColumns = []string{
	"id", "volume_id", "display_name", "salt", "crypt_hash", "expires_at", "no_snapshots",
	"source_project_id", "destination_project_id", "accepted",
	"created_at", "updated_at", "deleted_at", "deleted",
}

type transferListQuery struct {
	matchNone bool
	equals    map[string]string
	limit     int
	offset    int
}

func parseTransferListQuery(rawQuery string) (transferListQuery, error) {
	params := orderedQuery(rawQuery)
	query := transferListQuery{equals: map[string]string{}, limit: maxDetailPageLimit}
	if value, ok := firstQueryValue(params, "limit"); ok {
		limit, err := parseLimitParam(value)
		if err != nil {
			return transferListQuery{}, err
		}
		if limit > 0 {
			query.limit = min(limit, maxDetailPageLimit)
		}
	}
	if value, ok := firstQueryValue(params, "offset"); ok {
		offset, err := parseVolumeListOffset(value)
		if err != nil {
			return transferListQuery{}, err
		}
		query.offset = offset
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
	for key, value := range values {
		if !slices.Contains(transferColumns, strings.TrimRight(key, "~")) {
			query.matchNone = true
		}
		if slices.Contains([]string{"id", "volume_id", "display_name"}, key) {
			query.equals[key] = value
		}
	}
	return query, nil
}

func firstQueryValue(params []queryParam, key string) (string, bool) {
	index := slices.IndexFunc(params, func(param queryParam) bool { return param.key == key })
	if index < 0 {
		return "", false
	}
	return params[index].value, true
}

func (q transferListQuery) apply(transfers []domain.Transfer) []domain.Transfer {
	if q.matchNone {
		return []domain.Transfer{}
	}
	matched := slices.DeleteFunc(transfers, func(transfer domain.Transfer) bool {
		for key, value := range q.equals {
			var field string
			switch key {
			case "id":
				field = transfer.ID
			case "volume_id":
				field = transfer.VolumeID
			case "display_name":
				if !transfer.Name.Valid {
					return true
				}
				field = transfer.Name.Value
			}
			if field != value {
				return true
			}
		}
		return false
	})
	if q.offset >= len(matched) {
		return []domain.Transfer{}
	}
	return matched[q.offset:min(len(matched), q.offset+q.limit)]
}
