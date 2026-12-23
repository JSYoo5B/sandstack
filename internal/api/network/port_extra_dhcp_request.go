package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type extraDHCPOptionsError struct{ reason string }

func (e extraDHCPOptionsError) Error() string {
	return "Invalid input for operation: " + e.reason + "."
}

type extraDHCPOptionsOverflowError struct{}

func (extraDHCPOptionsOverflowError) Error() string {
	return "DHCP option IP version conversion overflow"
}

// Keep insertion order for Python diagnostics, while JSON duplicate keys use
// their final value. Whole-item duplicate checks precede in-place conversion.
type extraDHCPObject struct {
	keys   []string
	values map[string]any
}

func parseExtraDHCPOptions(raw json.RawMessage) ([]app.ExtraDHCPOptionChange, error) {
	if raw == nil {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, err := readExtraDHCPValue(decoder)
	if err != nil {
		return nil, extraDHCPOptionsError{reason: "Invalid extra DHCP options"}
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, extraDHCPOptionsError{reason: "Invalid extra DHCP options"}
	}
	if value == nil {
		return nil, nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, extraDHCPOptionsError{reason: "'" + extraDHCPText(value, false) + "' is not a list"}
	}
	var seen, duplicates []any
	for _, item := range items {
		if extraDHCPContains(seen, item) && !extraDHCPContains(duplicates, item) {
			duplicates = append(duplicates, item)
		} else {
			seen = append(seen, item)
		}
	}
	if len(duplicates) != 0 {
		texts := make([]string, len(duplicates))
		for i, item := range duplicates {
			texts[i] = extraDHCPText(item, false)
		}
		return nil, extraDHCPOptionsError{reason: "Duplicate items in the list: '" + strings.Join(texts, ", ") + "'"}
	}
	changes := make([]app.ExtraDHCPOptionChange, 0, len(items))
	for _, item := range items {
		object, ok := item.(*extraDHCPObject)
		if ok {
			for _, blankableSpec := range []bool{true, false} {
				change, valid, err := validateExtraDHCPOption(object, blankableSpec)
				if err != nil {
					return nil, err
				}
				if valid {
					changes = append(changes, change)
					break
				}
				if !blankableSpec {
					return nil, extraDHCPOptionsError{reason: "No valid key specs matched for: " + extraDHCPText(item, false)}
				}
			}
		} else {
			return nil, extraDHCPOptionsError{reason: "No valid key specs matched for: " + extraDHCPText(item, false)}
		}
	}
	return changes, nil
}

func validateExtraDHCPOption(object *extraDHCPObject, blankableSpec bool) (app.ExtraDHCPOptionChange, bool, error) {
	invalid := app.ExtraDHCPOptionChange{}
	nameValue, namePresent := object.values["opt_name"]
	value, valuePresent := object.values["opt_value"]
	if !namePresent || !valuePresent {
		return invalid, false, nil
	}
	for _, key := range object.keys {
		if key != "opt_name" && key != "opt_value" && key != "ip_version" {
			return invalid, false, nil
		}
	}
	name, valid := nameValue.(string)
	if !valid {
		return invalid, false, nil
	}
	if blankableSpec {
		if name != "router" && name != "classless-static-route" {
			return invalid, false, nil
		}
	} else if !extraDHCPOneline(name, 64) {
		return invalid, false, nil
	}
	var text *string
	if value != nil {
		given, valid := value.(string)
		if !valid || utf8.RuneCountInString(given) > 255 || (!blankableSpec && !extraDHCPOneline(given, 255)) {
			return invalid, false, nil
		}
		text = &given
	}
	version := "4"
	if rawVersion, exists := object.values["ip_version"]; exists {
		converted, valid, overflow := extraDHCPInteger(rawVersion)
		if overflow {
			return invalid, false, extraDHCPOptionsOverflowError{}
		}
		if !valid {
			return invalid, false, extraDHCPOptionsError{reason: "'" + extraDHCPText(rawVersion, false) + "' is not an integer"}
		}
		object.values["ip_version"] = json.Number(converted)
		version = converted
	}
	if version != "4" && version != "6" {
		return invalid, false, nil
	}
	ipVersion := 4
	if version == "6" {
		ipVersion = 6
	}
	return app.ExtraDHCPOptionChange{Name: name, Value: text, IPVersion: ipVersion}, true, nil
}

func extraDHCPOneline(value string, maximum int) bool {
	if utf8.RuneCountInString(value) > maximum || pythontext.TrimSpace(value) == "" {
		return false
	}
	lines := 0
	for len(value) > 0 {
		lines++
		end := strings.IndexFunc(value, func(r rune) bool {
			return r == '\n' || r == '\r' || r == '\v' || r == '\f' ||
				(r >= '\x1c' && r <= '\x1e') || r == '\u0085' || r == '\u2028' || r == '\u2029'
		})
		if end < 0 {
			break
		}
		_, width := utf8.DecodeRuneInString(value[end:])
		if value[end] == '\r' && end+1 < len(value) && value[end+1] == '\n' {
			width++
		}
		value = value[end+width:]
	}
	return lines <= 1
}

func extraDHCPInteger(value any) (string, bool, bool) {
	switch value := value.(type) {
	case bool:
		if value {
			return "1", true, false
		}
		return "0", true, false
	case string:
		digits := 0
		for _, character := range value {
			if _, valid := integers.NormalizeDecimalDigits(string(character)); valid {
				digits++
			}
		}
		if digits > 4300 {
			return "", false, false
		}
		decimal, valid := integers.Parse(value)
		return decimal, valid, false
	case json.Number:
		if !strings.ContainsAny(string(value), ".eE") {
			decimal, valid := integers.Parse(string(value))
			return decimal, valid, false
		}
		number, _ := value.Float64()
		if math.IsInf(number, 0) || math.IsNaN(number) {
			return "", false, true
		}
		integer, _ := new(big.Float).SetFloat64(number).Int(nil)
		return integer.String(), true, false
	default:
		return "", false, false
	}
}

func readExtraDHCPValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delimiter, ok := token.(json.Delim); ok {
		if delimiter == '{' {
			object := &extraDHCPObject{values: map[string]any{}}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				name := key.(string)
				value, err := readExtraDHCPValue(decoder)
				if err != nil {
					return nil, err
				}
				if _, exists := object.values[name]; !exists {
					object.keys = append(object.keys, name)
				}
				object.values[name] = value
			}
			_, err := decoder.Token()
			return object, err
		}
		var array []any
		for decoder.More() {
			value, err := readExtraDHCPValue(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		_, err := decoder.Token()
		return array, err
	}
	return token, nil
}

func extraDHCPContains(items []any, value any) bool {
	for _, item := range items {
		if extraDHCPEqual(item, value) {
			return true
		}
	}
	return false
}

func extraDHCPEqual(a, b any) bool {
	if left, ok := a.(json.Number); ok {
		if right, ok := b.(json.Number); ok {
			leftFloat, _ := left.Float64()
			rightFloat, _ := right.Float64()
			if strings.ContainsAny(string(left), ".eE") && strings.ContainsAny(string(right), ".eE") &&
				math.IsInf(leftFloat, 0) && leftFloat == rightFloat {
				return true
			}
		}
	}
	if left, ok := a.(*extraDHCPObject); ok {
		right, ok := b.(*extraDHCPObject)
		if !ok || len(left.keys) != len(right.keys) {
			return false
		}
		for _, key := range left.keys {
			other, exists := right.values[key]
			if !exists || !extraDHCPEqual(left.values[key], other) {
				return false
			}
		}
		return true
	}
	if left, ok := a.([]any); ok {
		right, ok := b.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !extraDHCPEqual(left[i], right[i]) {
				return false
			}
		}
		return true
	}
	left, leftNumeric := extraDHCPNumeric(a)
	right, rightNumeric := extraDHCPNumeric(b)
	if leftNumeric || rightNumeric {
		return leftNumeric && rightNumeric && left.Cmp(right) == 0
	}
	if text, ok := a.(string); ok {
		other, ok := b.(string)
		return ok && text == other
	}
	return a == nil && b == nil
}

func extraDHCPNumeric(value any) (*big.Rat, bool) {
	if boolean, ok := value.(bool); ok {
		if boolean {
			return big.NewRat(1, 1), true
		}
		return big.NewRat(0, 1), true
	}
	if number, ok := value.(json.Number); ok {
		if strings.ContainsAny(string(number), ".eE") {
			floating, _ := number.Float64()
			if math.IsInf(floating, 0) {
				return nil, false
			}
			return new(big.Rat).SetFloat64(floating), true
		}
		integer, ok := new(big.Int).SetString(string(number), 10)
		if ok {
			return new(big.Rat).SetInt(integer), true
		}
	}
	return nil, false
}

func extraDHCPText(value any, nested bool) string {
	switch value := value.(type) {
	case *extraDHCPObject:
		items := make([]string, 0, len(value.keys))
		for _, key := range value.keys {
			items = append(items, extraDHCPString(key)+": "+extraDHCPText(value.values[key], true))
		}
		return "{" + strings.Join(items, ", ") + "}"
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = extraDHCPText(item, true)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case string:
		if nested {
			return extraDHCPString(value)
		}
		return value
	case json.Number:
		if !strings.ContainsAny(string(value), ".eE") {
			integer, valid := new(big.Int).SetString(string(value), 10)
			if valid {
				return integer.String()
			}
		}
		floating, _ := value.Float64()
		if math.IsInf(floating, 1) {
			return "inf"
		}
		if math.IsInf(floating, -1) {
			return "-inf"
		}
		return pythontext.NumberRepr(value)
	case bool:
		if value {
			return "True"
		}
		return "False"
	default:
		return "None"
	}
}

func extraDHCPString(value string) string {
	quote := '\''
	if strings.ContainsRune(value, '\'') && !strings.ContainsRune(value, '"') {
		quote = '"'
	}
	var builder strings.Builder
	builder.WriteRune(quote)
	for _, r := range value {
		switch {
		case r == quote || r == '\\':
			builder.WriteByte('\\')
			builder.WriteRune(r)
		case r == '\n':
			builder.WriteString(`\n`)
		case r == '\r':
			builder.WriteString(`\r`)
		case r == '\t':
			builder.WriteString(`\t`)
		case !pythontext.IsPrint(r):
			if r <= 255 {
				fmt.Fprintf(&builder, `\x%02x`, r)
			} else if r <= 65535 {
				fmt.Fprintf(&builder, `\u%04x`, r)
			} else {
				fmt.Fprintf(&builder, `\U%08x`, r)
			}
		default:
			builder.WriteRune(r)
		}
	}
	builder.WriteRune(quote)
	return builder.String()
}
