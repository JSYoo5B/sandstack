package network

import (
	"encoding/json"
	"net/url"
)

// Neutron keeps only the requested attributes that exist and ignores unknown
// names and empty values.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L215-L222
func requestedFields(query url.Values) []string {
	var fields []string
	for _, field := range query["fields"] {
		if field != "" {
			fields = append(fields, field)
		}
	}
	return fields
}

func selectFields(body any, fields []string) any {
	if len(fields) == 0 {
		return body
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return body
	}
	var attributes map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &attributes); err != nil {
		return body
	}
	selected := make(map[string]json.RawMessage, len(fields))
	for _, field := range fields {
		if value, ok := attributes[field]; ok {
			selected[field] = value
		}
	}
	return selected
}
