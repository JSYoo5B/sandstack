package identity

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Global preprocessing validates nonempty bodies before legacy extraction.
// Legacy resources still treat empty/falsey input as {} and defer member
// shape failures until after policy enforcement.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L898-L900
func readLegacyMember(w http.ResponseWriter, r *http.Request, key string) (any, func() error) {
	return readLegacyMemberDefault(w, r, key, &object{values: map[string]any{}})
}

func readLegacyMemberDefault(w http.ResponseWriter, r *http.Request, key string, empty any) (any, func() error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return empty, nil
	}
	value, err := decodeOrdered(data)
	if err != nil || !legacyJSONTruthy(value) {
		return empty, nil
	}
	root, ok := value.(*object)
	if !ok {
		return nil, func() error { return appidentity.ErrUnexpected }
	}
	member, exists := root.get(key)
	if !exists {
		member = empty
	}
	return member, nil
}

func legacyJSONTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case json.Number:
		number, _ := value.Float64()
		return number != 0
	case []any:
		return len(value) > 0
	case *object:
		return len(value.keys) > 0
	default:
		return true
	}
}

// _normalize_dict changes only top-level keys and preserves insertion order.
func normalizeLegacyMember(value any) (*object, bool) {
	body, ok := value.(*object)
	if !ok {
		return nil, false
	}
	result := &object{values: make(map[string]any, len(body.keys))}
	for _, key := range body.keys {
		normalized := strings.NewReplacer(":", "_", "-", "_").Replace(key)
		if _, exists := result.values[normalized]; !exists {
			result.keys = append(result.keys, normalized)
		}
		result.values[normalized] = body.values[key]
	}
	return result, true
}

// Keep arbitrary JSON integers intact instead of rounding them through float64.
func plainLegacyValue(value any) any {
	switch value := value.(type) {
	case json.Number:
		if value == "-0" {
			return json.Number("0")
		}
		// Python's JSON loader preserves arbitrary integers but decodes
		// decimal/exponent literals as binary64 floating-point values.
		if strings.ContainsAny(string(value), ".eE") {
			if number, err := value.Float64(); err == nil {
				return number
			}
		}
		return value
	case *object:
		if value == nil {
			return nil
		}
		result := make(map[string]any, len(value.keys))
		for _, key := range value.keys {
			result[key] = plainLegacyValue(value.values[key])
		}
		return result
	case []any:
		result := make([]any, len(value))
		for i, item := range value {
			result[i] = plainLegacyValue(item)
		}
		return result
	default:
		return value
	}
}
