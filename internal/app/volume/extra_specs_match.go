package volume

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var errExtraSpecNotComparable = errors.New("the extra spec cannot be compared with the capability")

var pythonTrueStrings = []string{"1", "t", "true", "on", "y", "yes"}

func pythonBool(value any) bool {
	return slices.Contains(pythonTrueStrings, strings.ToLower(strings.TrimSpace(fmt.Sprint(value))))
}

func capabilityEquals(capability any, value string) bool {
	switch typed := capability.(type) {
	case nil:
		return false
	case bool:
		return typed == pythonBool(value)
	default:
		return fmt.Sprint(typed) == value
	}
}

// satisfiesExtraSpecs applies Cinder's CapabilitiesFilter to one pool.
func satisfiesExtraSpecs(capabilities map[string]any, specs map[string]domain.NullableText) (bool, error) {
	for _, key := range slices.Sorted(maps.Keys(specs)) {
		requirement := specs[key]
		scope := strings.Split(key, ":")
		if len(scope) > 1 && scope[0] != "capabilities" {
			continue
		}
		if scope[0] == "capabilities" {
			scope = scope[1:]
		}
		var capability any = capabilities
		for _, name := range scope {
			nested, ok := capability.(map[string]any)
			if !ok {
				return false, nil
			}
			if capability, ok = nested[name]; !ok {
				return false, nil
			}
		}
		if !requirement.Valid {
			if capability != nil {
				return false, nil
			}
			continue
		}
		matched, err := matchExtraSpec(capability, requirement.Value)
		if err != nil || !matched {
			return false, err
		}
	}
	return true, nil
}

var numericOperators = map[string]func(float64, float64) bool{
	"=":  func(x, y float64) bool { return x >= y },
	"==": func(x, y float64) bool { return x == y },
	"!=": func(x, y float64) bool { return x != y },
	">=": func(x, y float64) bool { return x >= y },
	"<=": func(x, y float64) bool { return x <= y },
}

var orderingOperators = map[string]func(string, string) bool{
	"s>=": func(x, y string) bool { return x >= y },
	"s>":  func(x, y string) bool { return x > y },
	"s<=": func(x, y string) bool { return x <= y },
	"s<":  func(x, y string) bool { return x < y },
}

// matchExtraSpec follows Cinder's extra_specs_ops. An error stands for the
// exceptions that escape it.
func matchExtraSpec(capability any, requirement string) (bool, error) {
	text, isText := capability.(string)
	words := strings.Fields(requirement)
	if len(words) == 0 {
		return isText && text == requirement, nil
	}
	operator, operands := words[0], words[1:]
	numeric, isNumeric := numericOperators[operator]
	ordering, isOrdering := orderingOperators[operator]
	switch operator {
	case "<or>", "<is>", "<in>", "s==", "s!=":
	default:
		if !isNumeric && !isOrdering {
			return isText && text == requirement, nil
		}
	}
	switch {
	case capability == nil:
		return false, nil
	case operator == "<or>":
		if len(operands) == 0 {
			return false, errExtraSpecNotComparable
		}
		for i := 0; i < len(operands); i += 2 {
			if isText && operands[i] == text {
				return true, nil
			}
		}
		return false, nil
	case len(operands) == 0:
		return false, nil
	}
	operand := operands[0]
	switch {
	case operator == "<is>":
		return pythonBool(capability) == pythonBool(operand), nil
	case operator == "s==":
		return isText && text == operand, nil
	case operator == "s!=":
		return !isText || text != operand, nil
	case operator == "<in>":
		if isText {
			return strings.Contains(text, operand), nil
		}
		if nested, ok := capability.(map[string]any); ok {
			_, found := nested[operand]
			return found, nil
		}
		return false, errExtraSpecNotComparable
	case isOrdering:
		if !isText {
			return false, errExtraSpecNotComparable
		}
		return ordering(text, operand), nil
	}
	if _, ok := capability.(map[string]any); ok {
		return false, errExtraSpecNotComparable
	}
	actual, actualErr := pythonFloat(capability)
	wanted, wantedErr := pythonFloat(operand)
	return actualErr == nil && wantedErr == nil && numeric(actual, wanted), nil
}

func pythonFloat(value any) (float64, error) {
	if flag, ok := value.(bool); ok {
		if flag {
			return 1, nil
		}
		return 0, nil
	}
	return strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(value)), 64)
}
