package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	maxJSONBodyBytes  = 1 << 20
	clientErrorSuffix = " The server could not comply with the request since it is either malformed or " +
		"otherwise incorrect. The client is assumed to be in error."
)

var errEmptyBody = errors.New("request body is empty")

type object struct {
	keys   []string
	values map[string]any
}

func (o *object) get(key string) (any, bool) {
	value, found := o.values[key]
	return value, found
}

func readJSONObject(w http.ResponseWriter, r *http.Request) (*object, string) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return nil, "Expecting to find valid JSON in request body." + clientErrorSuffix
	}
	if len(data) == 0 {
		return &object{values: map[string]any{}}, ""
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) {
			return nil, "Expecting to find application/json in Content-Type header." + clientErrorSuffix
		}
	}
	decoded, err := decodeOrdered(data)
	if err != nil {
		return nil, "Expecting to find valid JSON in request body." + clientErrorSuffix
	}
	body, ok := decoded.(*object)
	if !ok {
		return nil, "Expecting to find valid JSON object in request body." + clientErrorSuffix
	}
	return body, ""
}

func decodeOrdered(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("trailing data after JSON value")
	}
	return value, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch delimiter := token.(type) {
	case json.Delim:
		if delimiter == '[' {
			items := []any{}
			for decoder.More() {
				item, err := decodeValue(decoder)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			_, err := decoder.Token()
			return items, err
		}
		result := &object{values: map[string]any{}}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key := keyToken.(string)
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			if _, duplicate := result.values[key]; !duplicate {
				result.keys = append(result.keys, key)
			}
			result.values[key] = value
		}
		_, err := decoder.Token()
		return result, err
	}
	return token, nil
}

func plain(value any) any {
	switch typed := value.(type) {
	case *object:
		result := make(map[string]any, len(typed.keys))
		for _, key := range typed.keys {
			result[key] = plain(typed.values[key])
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = plain(item)
		}
		return result
	case json.Number:
		if integer, err := typed.Int64(); err == nil {
			return integer
		}
		number, _ := typed.Float64()
		return number
	}
	return value
}

type schema struct {
	types                []string
	enum                 []any
	minLength, maxLength int
	pattern              string
	format               string
	properties           []property
	required             []string
	oneOfRequired        [][]string
	oneOf                []schema
	definition           pyDict
	additionalProperties *bool
	items                *schema
	minItems, maxItems   int
	uniqueItems          bool
	minProperties        int
	maxProperties        int
	minimum              *float64
	maximum              *float64
}

type property struct {
	name   string
	schema schema
}

type schemaError struct {
	path    []string
	value   any
	message string
}

func (s schema) validate(instance any) (string, bool) {
	var found []schemaError
	s.check(instance, nil, &found)
	if len(found) == 0 {
		return "", true
	}
	best := found[0]
	for _, candidate := range found[1:] {
		if len(candidate.path) < len(best.path) {
			best = candidate
		}
	}
	if len(best.path) == 0 {
		return best.message, false
	}
	return fmt.Sprintf("Invalid input for field/attribute %s. Value: %s. %s",
		best.path[len(best.path)-1], pythonStr(best.value), best.message), false
}

func (s schema) check(instance any, path []string, found *[]schemaError) {
	fail := func(message string) {
		*found = append(*found, schemaError{path: slices.Clone(path), value: instance, message: message})
	}
	if len(s.types) > 0 && !slices.ContainsFunc(s.types, func(kind string) bool { return isType(instance, kind) }) {
		quoted := make([]string, len(s.types))
		for i, kind := range s.types {
			quoted[i] = pythonRepr(kind)
		}
		fail(pythonRepr(instance) + " is not of type " + strings.Join(quoted, ", "))
	}
	if s.enum != nil && !slices.ContainsFunc(s.enum, func(allowed any) bool { return jsonEqual(allowed, instance) }) {
		fail(pythonRepr(instance) + " is not one of " + pythonRepr(s.enum))
	}
	if len(s.oneOf) > 0 {
		var matches []string
		for _, branch := range s.oneOf {
			var errors []schemaError
			branch.check(instance, path, &errors)
			if len(errors) == 0 {
				matches = append(matches, pyRepr(branch.definition))
			}
		}
		switch len(matches) {
		case 0:
			fail(pythonRepr(instance) + " is not valid under any of the given schemas")
		case 1:
		default:
			// Draft4 reports later successful alternatives before the first
			// successful alternative found while iterating the branches.
			matches = append(matches[1:], matches[0])
			fail(pythonRepr(instance) + " is valid under each of " + strings.Join(matches, ", "))
		}
	}
	if text, ok := instance.(string); ok {
		length := utf8.RuneCountInString(text)
		if s.minLength > 0 && length < s.minLength {
			if s.minLength == 1 {
				fail(pythonRepr(text) + " should be non-empty")
			} else {
				fail(pythonRepr(text) + " is too short")
			}
		}
		if s.maxLength > 0 && length > s.maxLength {
			fail(pythonRepr(text) + " is too long")
		}
		if s.pattern != "" && !matchesSchemaPattern(s.pattern, text) {
			fail(pythonRepr(text) + " does not match " + pythonRepr(s.pattern))
		}
		if s.format == "uuid" && !uuidLike(text) {
			fail(pythonRepr(text) + " is not a " + pythonRepr(s.format))
		}
	}
	if number, ok := instance.(json.Number); ok {
		if s.minimum != nil {
			if comparison, valid := compareSchemaNumber(number, *s.minimum); valid && comparison < 0 {
				fail(pythonRepr(number) + " is less than the minimum of " +
					strconv.FormatFloat(*s.minimum, 'f', -1, 64))
			}
		}
		if s.maximum != nil {
			if comparison, valid := compareSchemaNumber(number, *s.maximum); valid && comparison > 0 {
				fail(pythonRepr(number) + " is greater than the maximum of " +
					strconv.FormatFloat(*s.maximum, 'f', -1, 64))
			}
		}
	}
	if items, ok := instance.([]any); ok {
		if s.minItems > 0 && len(items) < s.minItems {
			fail(pythonRepr(items) + " should be non-empty")
		}
		if s.maxItems > 0 && len(items) > s.maxItems {
			fail(pythonRepr(items) + " is too long")
		}
		if s.uniqueItems && !unique(items) {
			fail(pythonRepr(items) + " has non-unique elements")
		}
		if s.items != nil {
			for i, item := range items {
				s.items.check(item, append(slices.Clone(path), strconv.Itoa(i)), found)
			}
		}
	}
	members, ok := instance.(*object)
	if !ok {
		return
	}
	for _, property := range s.properties {
		if value, present := members.get(property.name); present {
			property.schema.check(value, append(slices.Clone(path), property.name), found)
		}
	}
	if s.minProperties > 0 && len(members.keys) < s.minProperties {
		if s.minProperties == 1 {
			fail(pythonRepr(members) + " should be non-empty")
		} else {
			fail(pythonRepr(members) + " does not have enough properties")
		}
	}
	if s.maxProperties > 0 && len(members.keys) > s.maxProperties {
		fail(pythonRepr(members) + " has too many properties")
	}
	if len(s.oneOfRequired) > 0 {
		var matches []string
		for _, required := range s.oneOfRequired {
			if slices.ContainsFunc(required, func(key string) bool { _, present := members.get(key); return !present }) {
				continue
			}
			names := make([]any, len(required))
			for i, name := range required {
				names[i] = name
			}
			matches = append(matches, "{'required': "+pythonRepr(names)+"}")
		}
		switch len(matches) {
		case 0:
			fail(pythonRepr(instance) + " is not valid under any of the given schemas")
		case 1:
		default:
			matches = append(matches[1:], matches[0])
			fail(pythonRepr(instance) + " is valid under each of " + strings.Join(matches, ", "))
		}
	}
	for _, name := range s.required {
		if _, present := members.get(name); !present {
			fail(pythonRepr(name) + " is a required property")
		}
	}
	if s.additionalProperties != nil && !*s.additionalProperties {
		var extra []string
		for _, key := range members.keys {
			if !slices.ContainsFunc(s.properties, func(p property) bool { return p.name == key }) {
				extra = append(extra, pythonRepr(key))
			}
		}
		slices.Sort(extra)
		switch len(extra) {
		case 0:
		case 1:
			fail("Additional properties are not allowed (" + extra[0] + " was unexpected)")
		default:
			fail("Additional properties are not allowed (" + strings.Join(extra, ", ") + " were unexpected)")
		}
	}
}

func isType(instance any, kind string) bool {
	switch kind {
	case "null":
		return instance == nil
	case "boolean":
		_, ok := instance.(bool)
		return ok
	case "string":
		_, ok := instance.(string)
		return ok
	case "object":
		_, ok := instance.(*object)
		return ok
	case "array":
		_, ok := instance.([]any)
		return ok
	case "integer":
		number, ok := instance.(json.Number)
		if !ok {
			return false
		}
		if !strings.ContainsAny(string(number), ".eE") {
			_, valid := new(big.Int).SetString(string(number), 10)
			return valid
		}
		value, err := number.Float64()
		return err == nil && value == math.Trunc(value)
	case "number":
		_, ok := instance.(json.Number)
		return ok
	}
	return false
}

// JSON integer literals retain Python's arbitrary precision. Decimal literals
// use the same binary64 comparison as the upstream JSON decoder.
func compareSchemaNumber(number json.Number, bound float64) (int, bool) {
	if !strings.ContainsAny(string(number), ".eE") {
		if integer, valid := new(big.Int).SetString(string(number), 10); valid {
			threshold := new(big.Rat).SetFloat64(bound)
			if threshold == nil {
				return 0, false
			}
			return new(big.Rat).SetInt(integer).Cmp(threshold), true
		}
	}
	value, err := number.Float64()
	if (err != nil && !math.IsInf(value, 0)) || math.IsNaN(value) {
		return 0, false
	}
	if value < bound {
		return -1, true
	}
	if value > bound {
		return 1, true
	}
	return 0, true
}

func jsonEqual(left, right any) bool {
	leftNumber, leftIsNumber := left.(json.Number)
	rightNumber, rightIsNumber := right.(json.Number)
	if leftIsNumber || rightIsNumber {
		if !leftIsNumber || !rightIsNumber {
			return false
		}
		a, errA := leftNumber.Float64()
		b, errB := rightNumber.Float64()
		return errA == nil && errB == nil && a == b
	}
	switch typed := left.(type) {
	case []any:
		other, ok := right.([]any)
		return ok && slices.EqualFunc(typed, other, jsonEqual)
	case *object:
		other, ok := right.(*object)
		if !ok || len(typed.keys) != len(other.keys) {
			return false
		}
		for _, key := range typed.keys {
			value, found := other.get(key)
			if !found || !jsonEqual(typed.values[key], value) {
				return false
			}
		}
		return true
	}
	return left == right
}

func unique(items []any) bool {
	for i := range items {
		for j := i + 1; j < len(items); j++ {
			if jsonEqual(items[i], items[j]) {
				return false
			}
		}
	}
	return true
}

func pythonStr(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return pythonRepr(value)
}

func pythonRepr(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case string:
		return pythonStringRepr(typed)
	case json.Number:
		return pythonNumberRepr(typed)
	case []any:
		items := make([]string, len(typed))
		for i, item := range typed {
			items[i] = pythonRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *object:
		members := make([]string, len(typed.keys))
		for i, key := range typed.keys {
			members[i] = pythonStringRepr(key) + ": " + pythonRepr(typed.values[key])
		}
		return "{" + strings.Join(members, ", ") + "}"
	}
	return fmt.Sprint(value)
}

func pythonNumberRepr(number json.Number) string {
	text := number.String()
	if text == "-0" {
		return "0"
	}
	if !strings.ContainsAny(text, ".eE") {
		return text
	}
	value, err := number.Float64()
	if math.IsInf(value, 0) {
		if value > 0 {
			return "inf"
		}
		return "-inf"
	}
	if err != nil {
		return text
	}
	magnitude := math.Abs(value)
	if value != 0 && (magnitude >= 1e16 || magnitude < 1e-4) {
		formatted := strconv.FormatFloat(value, 'e', -1, 64)
		mantissa, exponent, _ := strings.Cut(formatted, "e")
		sign := exponent[:1]
		digits := strings.TrimLeft(exponent[1:], "0")
		if len(digits) < 2 {
			digits = fmt.Sprintf("%02s", digits)
		}
		return mantissa + "e" + sign + digits
	}
	formatted := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(formatted, ".") {
		formatted += ".0"
	}
	return formatted
}

func pythonStringRepr(text string) string {
	quote := byte('\'')
	if strings.Contains(text, "'") && !strings.Contains(text, "\"") {
		quote = '"'
	}
	var builder strings.Builder
	builder.WriteByte(quote)
	for _, r := range text {
		switch {
		case r == '\\':
			builder.WriteString(`\\`)
		case r == rune(quote):
			builder.WriteByte('\\')
			builder.WriteByte(quote)
		case r == '\n':
			builder.WriteString(`\n`)
		case r == '\r':
			builder.WriteString(`\r`)
		case r == '\t':
			builder.WriteString(`\t`)
		case !unicode.IsPrint(r) && r <= 0xff:
			fmt.Fprintf(&builder, `\x%02x`, r)
		case !unicode.IsPrint(r) && r <= 0xffff:
			fmt.Fprintf(&builder, `\u%04x`, r)
		case !unicode.IsPrint(r):
			fmt.Fprintf(&builder, `\U%08x`, r)
		default:
			builder.WriteRune(r)
		}
	}
	builder.WriteByte(quote)
	return builder.String()
}

// Keystone's name pattern uses Python Unicode whitespace, which differs from Go's Perl classes.
func matchesSchemaPattern(pattern, value string) bool {
	if pattern == `[\S]+` {
		return pythontext.TrimSpace(value) != ""
	}
	if pattern == `^[a-zA-Z0-9-]+$` {
		// Python's $ also matches just before one final newline.
		value = strings.TrimSuffix(value, "\n")
	}
	return regexp.MustCompile(pattern).MatchString(value)
}
