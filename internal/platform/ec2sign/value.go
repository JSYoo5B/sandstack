package ec2sign

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Ec2Signer stringifies arbitrary JSON parameter values with Python str,
// including repr for values nested inside containers.
func pythonString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return pythonRepr(value)
}

func pythonRepr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case string:
		quote := byte('\'')
		if strings.Contains(value, "'") && !strings.Contains(value, `"`) {
			quote = '"'
		}
		var result strings.Builder
		result.WriteByte(quote)
		for _, character := range value {
			switch {
			case character == '\\' || character == rune(quote):
				result.WriteByte('\\')
				result.WriteRune(character)
			case character == '\n':
				result.WriteString(`\n`)
			case character == '\r':
				result.WriteString(`\r`)
			case character == '\t':
				result.WriteString(`\t`)
			case !unicode.IsPrint(character) && character <= 0xff:
				fmt.Fprintf(&result, `\x%02x`, character)
			case !unicode.IsPrint(character) && character <= 0xffff:
				fmt.Fprintf(&result, `\u%04x`, character)
			case !unicode.IsPrint(character):
				fmt.Fprintf(&result, `\U%08x`, character)
			default:
				result.WriteRune(character)
			}
		}
		result.WriteByte(quote)
		return result.String()
	case bool:
		if value {
			return "True"
		}
		return "False"
	case json.Number:
		if !strings.ContainsAny(string(value), ".eE") {
			if value == "-0" {
				return "0"
			}
			return string(value)
		}
		parsed, err := value.Float64()
		if err != nil && !math.IsInf(parsed, 0) {
			return string(value)
		}
		return pythonFloat(parsed)
	case float64:
		return pythonFloat(value)
	case []any:
		parts := make([]string, len(value))
		for i, item := range value {
			parts[i] = pythonRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case Object:
		value = normalized(value)
		parts := make([]string, len(value))
		for i, field := range value {
			parts[i] = pythonRepr(field.Name) + ": " + pythonRepr(field.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return fmt.Sprint(value)
	}
}

func pythonFloat(value float64) string {
	if math.IsInf(value, 1) {
		return "inf"
	}
	if math.IsInf(value, -1) {
		return "-inf"
	}
	if math.IsNaN(value) {
		return "nan"
	}
	if value != 0 && (math.Abs(value) >= 1e16 || math.Abs(value) < 1e-4) {
		return strconv.FormatFloat(value, 'e', -1, 64)
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

func typeName(value any) string {
	switch value := value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case []any:
		return "list"
	case Object:
		return "dict"
	case json.Number:
		if strings.ContainsAny(string(value), ".eE") {
			return "float"
		}
		return "int"
	case float64:
		return "float"
	case int, int64:
		return "int"
	}
	return "object"
}

func truthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case []any:
		return len(value) > 0
	case Object:
		return len(value) > 0
	case json.Number:
		number, _ := value.Float64()
		return number != 0
	case float64:
		return value != 0
	case int:
		return value != 0
	case int64:
		return value != 0
	}
	return true
}

func attributeError(value any, method string) error {
	return &UnexpectedError{Message: "'" + typeName(value) + "' object has no attribute '" + method + "'"}
}

func subscriptObject(value any) (Object, error) {
	if object, ok := value.(Object); ok {
		return normalized(object), nil
	}
	switch value.(type) {
	case []any:
		return nil, &TypeError{Message: "list indices must be integers or slices, not str"}
	case string:
		return nil, &TypeError{Message: "string indices must be integers, not 'str'"}
	default:
		return nil, &TypeError{Message: "'" + typeName(value) + "' object is not subscriptable"}
	}
}
