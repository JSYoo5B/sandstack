package image

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L372-L404
func hasBody(r *http.Request) bool {
	if r.ContentLength >= 0 {
		return r.ContentLength > 0
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		return true
	}
	return false
}

// decodeImageBody applies the checks of Glance's JSON request deserializer.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L411-L426
func decodeImageBody(data []byte) (any, error) {
	if len(data) == 0 {
		return nil, errImageBody
	}
	var body any
	if !utf8.Valid(data) || json.Unmarshal(data, &body) != nil {
		return nil, errImageJSON
	}
	switch body.(type) {
	case []any, map[string]any:
		return body, nil
	}
	return nil, errImageBodyType
}
