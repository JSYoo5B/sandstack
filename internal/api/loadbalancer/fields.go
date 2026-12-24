package loadbalancer

import (
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// object holds the decoded attributes a request gave. A null attribute is
// present with a nil value.
type object map[string]any

// kind converts one JSON value. A complaint is the text WSME appends to its
// invalid input message; err reports a value of another basic type or a problem
// deeper in the value.
type kind func(value any, path string) (converted any, complaint string, err error)

type attribute struct {
	name     string
	kind     kind
	required bool
}

func inputError(name string, value any, complaint string) error {
	return &clientError{message: fmt.Sprintf(
		"Invalid input for field/attribute %s. Value: '%s'. %s", name, pythonString(value), complaint)}
}

// decode reads a JSON object as WSME reads one of Octavia's types: unknown
// attributes first, then the known ones in the order they are declared.
func decode(value any, path string, attributes []attribute) (object, error) {
	given, ok := value.(map[string]any)
	if !ok {
		return nil, &crash{message: "'" + pythonType(value) + "' object has no attribute 'keys'"}
	}
	unknown := []string{}
	for name := range given {
		if !slices.ContainsFunc(attributes, func(known attribute) bool { return known.name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		noun := "attribute"
		if len(unknown) > 1 {
			noun += "s"
		}
		return nil, &clientError{message: fmt.Sprintf(
			"Unknown %s for argument %s: %s", noun, path, strings.Join(unknown, ", "))}
	}
	decoded := make(object)
	for _, known := range attributes {
		raw, present := given[known.name]
		if !present {
			if known.required {
				return nil, inputError(known.name, nil, "Mandatory field missing.")
			}
			continue
		}
		if raw == nil {
			decoded[known.name] = nil
			continue
		}
		converted, complaint, err := known.kind(raw, path+"."+known.name)
		if err != nil {
			return nil, err
		}
		if complaint != "" {
			return nil, inputError(known.name, raw, complaint)
		}
		decoded[known.name] = converted
	}
	return decoded, nil
}

func text(maximum int) kind {
	return func(value any, _ string) (any, string, error) {
		given, ok := value.(string)
		if !ok {
			return nil, "Value should be string", nil
		}
		if maximum > 0 && len([]rune(given)) > maximum {
			return nil, fmt.Sprintf("Value should have a maximum character requirement of %d", maximum), nil
		}
		return given, "", nil
	}
}

func matching(maximum int, pattern string, matches func(string) bool) kind {
	return func(value any, path string) (any, string, error) {
		given, complaint, err := text(maximum)(value, path)
		if err != nil || complaint != "" {
			return nil, complaint, err
		}
		if !matches(given.(string)) {
			return nil, "Value should match the pattern " + pattern, nil
		}
		return given, "", nil
	}
}

func checked(accepts func(string) bool, complaint string) kind {
	return func(value any, _ string) (any, string, error) {
		given, ok := value.(string)
		if !ok || !accepts(given) {
			return nil, complaint, nil
		}
		return given, "", nil
	}
}

// identifier keeps a UUID in the hyphenated lower case form that WSME returns.
func identifier(value any, _ string) (any, string, error) {
	given, _ := value.(string)
	digits := strings.NewReplacer("urn:", "", "uuid:", "").Replace(given)
	digits = strings.ReplaceAll(strings.Trim(digits, "{}"), "-", "")
	if len(digits) != 32 || strings.Trim(digits, "0123456789abcdefABCDEF") != "" {
		return nil, "Value should be UUID format", nil
	}
	digits = strings.ToLower(digits)
	return strings.Join(
		[]string{digits[:8], digits[8:12], digits[12:16], digits[16:20], digits[20:]}, "-"), "", nil
}

func address(value any, path string) (any, string, error) {
	return checked(func(given string) bool {
		parsed, err := netip.ParseAddr(given)
		return err == nil && parsed.Zone() == ""
	}, "Value should be IPv4 or IPv6 format")(value, path)
}

// cidr clears the host bits and takes a bare address for a single host.
func cidr(value any, _ string) (any, string, error) {
	given, _ := value.(string)
	prefix, err := netip.ParsePrefix(given)
	if err != nil {
		address, addressErr := netip.ParseAddr(given)
		if addressErr != nil || address.Zone() != "" {
			return nil, "Value should be IPv4 or IPv6 CIDR format", nil
		}
		prefix = netip.PrefixFrom(address, address.BitLen())
	}
	return prefix.Masked().String(), "", nil
}

func urlPath(value any, path string) (any, string, error) {
	return checked(func(given string) bool {
		return strings.HasPrefix(given, "/") && !strings.HasPrefix(given, "//") &&
			!strings.ContainsFunc(given, func(character rune) bool { return character <= ' ' })
	}, "Value must be a valid URL Path string")(value, path)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/validate.py#L51-L70
func redirectURL(value any, path string) (any, string, error) {
	return checked(func(given string) bool {
		// The scheme must be in lower case, which url.Parse does not insist on.
		if !strings.HasPrefix(given, "http://") && !strings.HasPrefix(given, "https://") ||
			strings.ContainsFunc(given, func(r rune) bool { return r <= ' ' || r >= 0x7f && r <= 0x9f }) {
			return false
		}
		parsed, err := url.Parse(given)
		return err == nil && parsed.Hostname() != ""
	}, "Value must be a valid URL string")(value, path)
}

func redirectCode(value any, _ string) (any, string, error) {
	number, err := pythonInt(value)
	if err != nil {
		return nil, "", err
	}
	if !slices.Contains(domain.RedirectHTTPCodes, number) {
		return nil, "Value should be one of: 301, 302, 303, 307, 308", nil
	}
	return number, "", nil
}

func oneOf(values ...string) kind {
	return checked(func(given string) bool { return slices.Contains(values, given) },
		"Value should be one of: "+strings.Join(values, ", "))
}

const noMaximum = math.MaxInt

func integer(minimum, maximum int) kind {
	return func(value any, _ string) (any, string, error) {
		number, err := pythonInt(value)
		switch {
		case err != nil:
			return nil, "", err
		case number < minimum:
			return nil, fmt.Sprintf("Value should be greater or equal to %d", minimum), nil
		case number > maximum:
			return nil, fmt.Sprintf("Value should be lower or equal to %d", maximum), nil
		}
		return number, "", nil
	}
}

func pythonInt(value any) (int, error) {
	switch given := value.(type) {
	case bool:
		if given {
			return 1, nil
		}
		return 0, nil
	case json.Number:
		if number, err := strconv.Atoi(given.String()); err == nil {
			return number, nil
		}
		number, err := given.Float64()
		if err == nil && math.Abs(number) < 1<<53 {
			return int(number), nil
		}
		if strings.HasPrefix(given.String(), "-") {
			return math.MinInt, nil
		}
		return math.MaxInt, nil
	case string:
		if number, err := strconv.Atoi(pythontext.TrimSpace(given)); err == nil {
			return number, nil
		}
		return 0, &conversionError{message: "invalid literal for int() with base 10: " + pythontext.Repr(given)}
	default:
		return 0, &crash{message: "int() argument must be a string, a bytes-like object or a real number, not '" +
			pythonType(value) + "'"}
	}
}

func boolean(value any, _ string) (any, string, error) {
	switch given := value.(type) {
	case bool:
		return given, "", nil
	case json.Number:
		if pythonType(given) == "int" {
			return strings.Trim(given.String(), "-0") != "", "", nil
		}
	case string:
		switch given {
		case "true", "t", "yes", "y", "on", "1":
			return true, "", nil
		case "false", "f", "no", "n", "off", "0":
			return false, "", nil
		}
	}
	return nil, "", &conversionError{message: "Value not an unambiguous boolean: " + pythonString(value)}
}

func httpVersion(value any, _ string) (any, string, error) {
	var number float64
	var err error
	switch given := value.(type) {
	case json.Number:
		number, err = given.Float64()
	case string:
		if number, err = strconv.ParseFloat(pythontext.TrimSpace(given), 64); err != nil {
			return nil, "", &conversionError{message: "could not convert string to float: " + pythontext.Repr(given)}
		}
	case bool:
		if given {
			number = 1
		}
	default:
		return nil, "", &crash{message: "float() argument must be a string or a real number, not '" +
			pythonType(value) + "'"}
	}
	if err != nil || number != 1.0 && number != 1.1 {
		return nil, "Value should be one of: 1.0, 1.1", nil
	}
	return number, "", nil
}

func listOf(item kind) kind {
	return func(value any, path string) (any, string, error) {
		given, ok := value.([]any)
		if !ok {
			return nil, "", &conversionError{message: "Value not a valid list: " + pythonString(value)}
		}
		converted := []any{}
		for _, entry := range given {
			next, complaint, err := item(entry, path)
			if err != nil || complaint != "" {
				return nil, complaint, err
			}
			converted = append(converted, next)
		}
		return converted, "", nil
	}
}

func textMap(maximum int) kind {
	return func(value any, path string) (any, string, error) {
		given, ok := value.(map[string]any)
		if !ok {
			return nil, "", &conversionError{message: "Value not a valid dict: " + pythonString(value)}
		}
		converted := make(map[string]string)
		for name, entry := range given {
			next, complaint, err := text(maximum)(entry, path)
			if err != nil || complaint != "" {
				return nil, complaint, err
			}
			converted[name] = next.(string)
		}
		return converted, "", nil
	}
}

func nested(attributes []attribute) kind {
	return func(value any, path string) (any, string, error) {
		decoded, err := decode(value, path, attributes)
		return decoded, "", err
	}
}

const (
	expectedCodesPattern = `^(\d{3}(\s*,\s*\d{3})*)$|^(\d{3}-\d{3})$`
	singleLinePattern    = `^[^\r\n]*$`
	cookieNamePattern    = `^[^\s,;\\]+$`
	domainNamePattern    = `^(?=.{1,253}\.?$)(?:(?!-|[^.]+_)[A-Za-z0-9-_]{1,63}(?<!-)(?:\.|$))+$`
)

var (
	expectedCodes = regexp.MustCompile(expectedCodesPattern)
	singleLine    = regexp.MustCompile(singleLinePattern)
	cookieName    = regexp.MustCompile(cookieNamePattern)
	domainLabel   = regexp.MustCompile(`^_?[A-Za-z0-9-]{1,63}$`)
)

// isDomainName checks what domainNamePattern does, whose lookarounds Go's
// regular expressions lack: an underscore may only start a label.
func isDomainName(name string) bool {
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if len(label) > 63 || !domainLabel.MatchString(label) ||
			strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

// pythonString renders a JSON value as Python's str does.
func pythonString(value any) string {
	if given, ok := value.(string); ok {
		return given
	}
	return pythonRepr(value)
}

func pythonRepr(value any) string {
	switch given := value.(type) {
	case nil:
		return "None"
	case bool:
		if given {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(given)
	case json.Number:
		return pythontext.NumberRepr(given)
	case []any:
		entries := []string{}
		for _, entry := range given {
			entries = append(entries, pythonRepr(entry))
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
			entries = append(entries, pythontext.Repr(name)+": "+pythonRepr(given[name]))
		}
		return "{" + strings.Join(entries, ", ") + "}"
	default:
		return fmt.Sprint(value)
	}
}

// or returns the attribute, or fallback when it is missing or null.
func or[T any](given object, name string, fallback T) T {
	if value, ok := given[name].(T); ok {
		return value
	}
	return fallback
}

// changed returns the new value of an attribute, reset when the request gives
// null, or nil when the request leaves it out.
func changed[T any](given object, name string, reset T) *T {
	value, present := given[name]
	if !present {
		return nil
	}
	if converted, ok := value.(T); ok {
		return &converted
	}
	return &reset
}

func (o object) has(name string) bool {
	_, present := o[name]
	return present
}

// texts returns a list of strings, or nil when it is missing or null.
func (o object) texts(name string) []string {
	given, ok := o[name].([]any)
	if !ok {
		return nil
	}
	values := []string{}
	for _, value := range given {
		values = append(values, value.(string))
	}
	return values
}

// changedTexts is changed for a list of strings. Null becomes reset.
func (o object) changedTexts(name string, reset []string) *[]string {
	if !o.has(name) {
		return nil
	}
	values := o.texts(name)
	if values == nil {
		values = reset
	}
	return &values
}

func (o object) objects(name string) []object {
	values := []object{}
	given, _ := o[name].([]any)
	for _, value := range given {
		if entry, ok := value.(object); ok {
			values = append(values, entry)
		}
	}
	return values
}

func (o object) number(name string) *int {
	if value, ok := o[name].(int); ok {
		return &value
	}
	return nil
}

func (o object) project() string {
	return or(o, "project_id", or(o, "tenant_id", ""))
}
