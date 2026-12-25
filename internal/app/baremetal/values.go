package baremetal

import (
	"encoding/json"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func optional(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// timeText is datetime.isoformat() in whole seconds, which is what a database
// column keeps.
func timeText(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format("2006-01-02T15:04:05") + "+00:00"
}

func orNull(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// Repr is Python's repr() of a decoded JSON value, which Ironic and jsonschema
// put in their messages. Go loses the order of object keys, so they are sorted.
func Repr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(value)
	case json.Number:
		return pythontext.NumberRepr(value)
	case int:
		return strconv.Itoa(value)
	case []string:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = pythontext.Repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = Repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		items := make([]string, 0, len(value))
		for _, key := range slices.Sorted(maps.Keys(value)) {
			items = append(items, pythontext.Repr(key)+": "+Repr(value[key]))
		}
		return "{" + strings.Join(items, ", ") + "}"
	default:
		return "None"
	}
}

func pythonString(value any) string {
	if value, ok := value.(string); ok {
		return value
	}
	return Repr(value)
}

// ParseBoolean is args.boolean, a strict bool_from_string.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py
func ParseBoolean(name string, value any) (bool, error) {
	if value, ok := value.(bool); ok {
		return value, nil
	}
	given := pythonString(value)
	switch strings.ToLower(pythontext.TrimSpace(given)) {
	case "1", "t", "true", "on", "y", "yes":
		return true, nil
	case "0", "f", "false", "off", "n", "no":
		return false, nil
	}
	return false, invalid("Invalid %s: Unrecognized value '%s', acceptable values are: "+
		"'0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y', 'yes'", name, given)
}

// ExceedsIntegerDigits reports a text that Python's int() refuses for its
// length, which would also take Go a long time to convert.
//
// https://docs.python.org/3/library/stdtypes.html#integer-string-conversion-length-limitation
func ExceedsIntegerDigits(value string) bool {
	const maximumDigits = 4300
	count := 0
	for _, character := range value {
		if unicode.IsDigit(character) {
			count++
		}
	}
	return count > maximumDigits
}

// parseInteger is Python's int() of a decoded JSON value. It refuses a number
// beyond the range of a float, which Python reads as infinity.
func parseInteger(value any) (*big.Int, bool) {
	var digits string
	switch value := value.(type) {
	case bool:
		if value {
			return big.NewInt(1), true
		}
		return new(big.Int), true
	case json.Number:
		digits = value.String()
		if strings.ContainsAny(digits, ".eE") {
			float, err := value.Float64()
			if err != nil {
				return nil, false
			}
			whole, _ := big.NewFloat(float).Int(nil)
			return whole, true
		}
	case string:
		if ExceedsIntegerDigits(value) {
			return nil, false
		}
		parsed, ok := integers.Parse(value)
		if !ok {
			return nil, false
		}
		digits = parsed
	default:
		return nil, false
	}
	if ExceedsIntegerDigits(digits) {
		return nil, false
	}
	return new(big.Int).SetString(digits, 10)
}

func checkUUID(name string, value any) error {
	given, ok := value.(string)
	if !ok {
		return invalid("Expected string for %s: %s", name, pythonString(value))
	}
	if !uuids.IsLike(given) {
		return invalid("Expected UUID for %s: %s", name, given)
	}
	return nil
}

var (
	macAddress = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	datapathID = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func normalizeMAC(value any) (string, bool) {
	given, ok := value.(string)
	lowered := strings.ToLower(given)
	return lowered, ok && macAddress.MatchString(lowered)
}

func documentOf(value any) map[string]any {
	document, _ := value.(map[string]any)
	return document
}

// numberOf is a stored integer in the form of a decoded JSON number.
func numberOf(value int) json.Number { return json.Number(strconv.Itoa(value)) }

func falsy(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case bool:
		return !value
	case string:
		return value == ""
	case json.Number:
		number, err := value.Float64()
		return err == nil && number == 0
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	default:
		return false
	}
}
