package volume

import (
	"errors"
	"fmt"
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
	for key, requirement := range specs {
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
			return false, errExtraSpecNotComparable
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

var textOperators = map[string]func(string, string) bool{
	"s==":  func(x, y string) bool { return x == y },
	"s!=":  func(x, y string) bool { return x != y },
	"s>=":  func(x, y string) bool { return x >= y },
	"s>":   func(x, y string) bool { return x > y },
	"s<=":  func(x, y string) bool { return x <= y },
	"s<":   func(x, y string) bool { return x < y },
	"<in>": strings.Contains,
}

// matchExtraSpec follows oslo.utils specs_matcher for scalar capabilities.
func matchExtraSpec(capability any, requirement string) (bool, error) {
	text, isText := capability.(string)
	words := strings.Fields(requirement)
	if len(words) == 0 {
		return isText && text == requirement, nil
	}
	operator, operands := words[0], words[1:]
	numeric, isNumeric := numericOperators[operator]
	textual, isTextual := textOperators[operator]
	switch {
	case operator != "<or>" && operator != "<is>" && operator != "<all-in>" && !isNumeric && !isTextual:
		return isText && text == requirement, nil
	case capability == nil:
		return false, nil
	case operator == "<all-in>":
		return false, errExtraSpecNotComparable
	case len(operands) == 0 && operator == "<or>":
		return false, errExtraSpecNotComparable
	case len(operands) == 0:
		return false, nil
	case operator == "<or>":
		for i := 0; i < len(operands); i += 2 {
			if isText && operands[i] == text {
				return true, nil
			}
		}
		return false, nil
	case operator == "<is>":
		return pythonBool(capability) == pythonBool(operands[0]), nil
	case isTextual:
		if !isText {
			return false, errExtraSpecNotComparable
		}
		return textual(text, operands[0]), nil
	}
	actual, actualErr := pythonFloat(capability)
	wanted, wantedErr := pythonFloat(operands[0])
	if actualErr != nil || wantedErr != nil {
		return false, errExtraSpecNotComparable
	}
	return numeric(actual, wanted), nil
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
