package pythontext

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// FloatRepr follows CPython's float.__repr__.
func FloatRepr(value float64) string {
	switch {
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	case math.IsNaN(value):
		return "nan"
	}
	magnitude := math.Abs(value)
	if value != 0 && (magnitude >= 1e16 || magnitude < 1e-4) {
		return strconv.FormatFloat(value, 'e', -1, 64)
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

// NumberRepr renders a decoded JSON number, leaving integers and numbers
// beyond the float range as written.
func NumberRepr(number json.Number) string {
	text := number.String()
	if !strings.ContainsAny(text, ".eE") {
		return text
	}
	value, err := number.Float64()
	if err != nil || math.IsInf(value, 0) {
		return text
	}
	return FloatRepr(value)
}
