package identity

import (
	"sort"
	"strings"
	"unicode/utf8"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type pyItem struct {
	key   string
	value any
}

type pyDict []pyItem

func (d pyDict) get(key string) (any, bool) {
	for _, item := range d {
		if item.key == key {
			return item.value, true
		}
	}
	return nil, false
}

func legacyValidate(definition pyDict, instance any) error {
	for _, keyword := range definition {
		if message, failed := legacyKeyword(definition, keyword, instance); failed {
			return appidentity.ValidationError{Message: message + "\n\nFailed validating " + pythonRepr(keyword.key) +
				" in schema:\n    " + pformatIndented(definition) + "\n\nOn instance:\n    " + pformatIndented(instance)}
		}
	}
	return nil
}

func legacyKeyword(definition pyDict, keyword pyItem, instance any) (string, bool) {
	switch keyword.key {
	case "type":
		var kinds []string
		switch value := keyword.value.(type) {
		case string:
			kinds = []string{value}
		case []any:
			for _, kind := range value {
				kinds = append(kinds, kind.(string))
			}
		}
		for _, kind := range kinds {
			if legacyIsType(instance, kind) {
				return "", false
			}
		}
		quoted := make([]string, len(kinds))
		for i, kind := range kinds {
			quoted[i] = pythonRepr(kind)
		}
		return pyRepr(instance) + " is not of type " + strings.Join(quoted, ", "), true

	case "minLength", "maxLength", "pattern":
		text, ok := instance.(string)
		if !ok {
			return "", false
		}
		length := int64(utf8.RuneCountInString(text))
		switch keyword.key {
		case "minLength":
			if minimum := keyword.value.(int64); length < minimum {
				if minimum == 1 {
					return pythonRepr(text) + " should be non-empty", true
				}
				return pythonRepr(text) + " is too short", true
			}
		case "maxLength":
			if length > keyword.value.(int64) {
				return pythonRepr(text) + " is too long", true
			}
		case "pattern":
			if pattern := keyword.value.(string); !matchesSchemaPattern(pattern, text) {
				return pythonRepr(text) + " does not match " + pythonRepr(pattern), true
			}
		}
	case "maxItems":
		if items, ok := instance.([]any); ok && int64(len(items)) > keyword.value.(int64) {
			return pyRepr(items) + " is too long", true
		}
	case "uniqueItems":
		if items, ok := instance.([]any); ok && !uniqueStrings(items) {
			return pyRepr(items) + " has non-unique elements", true
		}
	}
	return "", false
}

func legacyIsType(instance any, kind string) bool {
	switch kind {
	case "null":
		return instance == nil
	case "string":
		_, ok := instance.(string)
		return ok
	case "array":
		_, ok := instance.([]any)
		return ok
	}
	return false
}

func uniqueStrings(items []any) bool {
	seen := map[any]bool{}
	for _, item := range items {
		if seen[item] {
			return false
		}
		seen[item] = true
	}
	return true
}

func pformatIndented(value any) string {
	return strings.ReplaceAll(pformat(value), "\n", "\n    ")
}

func pformat(value any) string { return pyPrint.Format(shared(value)) }

var pyPrint = pythontext.Printer{Leaf: pythonRepr}

func pyRepr(value any) string { return pyPrint.Repr(shared(value)) }

func shared(value any) any {
	switch typed := value.(type) {
	case pyDict:
		dict := make(pythontext.Dict, len(typed))
		for i, item := range typed {
			dict[i] = pythontext.Entry{Key: item.key, Value: shared(item.value)}
		}
		return dict
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = shared(item)
		}
		return items
	case map[string]any:
		return shared(sortedDict(typed))
	}
	return value
}

func sortedDict(values map[string]any) pyDict {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	dict := make(pyDict, 0, len(keys))
	for _, key := range keys {
		dict = append(dict, pyItem{key: key, value: values[key]})
	}
	return dict
}
