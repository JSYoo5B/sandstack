package pythontext

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ValueRepr renders a decoded JSON value as Python's repr does. Numbers must be
// decoded as json.Number. The keys of an object come out sorted, because a
// decoded map has lost their order.
func ValueRepr(value any) string {
	switch given := value.(type) {
	case nil:
		return "None"
	case bool:
		if given {
			return "True"
		}
		return "False"
	case string:
		return Repr(given)
	case json.Number:
		return NumberRepr(given)
	case []any:
		entries := []string{}
		for _, entry := range given {
			entries = append(entries, ValueRepr(entry))
		}
		return "[" + strings.Join(entries, ", ") + "]"
	case map[string]any:
		names := []string{}
		for name := range given {
			names = append(names, name)
		}
		slices.Sort(names)
		entries := []string{}
		for _, name := range names {
			entries = append(entries, Repr(name)+": "+ValueRepr(given[name]))
		}
		return "{" + strings.Join(entries, ", ") + "}"
	default:
		return fmt.Sprint(value)
	}
}
