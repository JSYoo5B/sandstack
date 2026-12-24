package image

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

func parseImageMinimumUpdate(raw json.RawMessage, field string) (*int, error) {
	negative := func(value string) (*int, error) {
		return nil, errors.New("Invalid value '" + value + "' for parameter '" + field + "': Cannot be a negative value")
	}
	var minimum *int
	if json.Unmarshal(raw, &minimum) == nil && minimum != nil {
		if *minimum < 0 {
			return negative(strings.TrimSpace(string(raw)))
		}
		return minimum, nil
	}
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, "-") && !strings.ContainsAny(text, ".eE") && json.Valid(raw) {
		return negative(text)
	}

	// Python JSON numbers with a decimal point or exponent become floats;
	// jsonschema accepts them as integers when they have no fractional part.
	var number *float64
	if json.Unmarshal(raw, &number) != nil || number == nil || math.Trunc(*number) != *number {
		return nil, errImageMinimum
	}
	if *number < 0 {
		format := byte('e')
		if magnitude := math.Abs(*number); magnitude >= 1e-4 && magnitude < 1e16 {
			format = 'f'
		}
		text := strconv.FormatFloat(*number, format, -1, 64)
		if !strings.ContainsAny(text, ".e") {
			text += ".0"
		}
		return negative(text)
	}
	if *number >= math.Ldexp(1, strconv.IntSize-1) {
		largest := math.MaxInt
		return &largest, nil
	}
	value := int(*number)
	return &value, nil
}
