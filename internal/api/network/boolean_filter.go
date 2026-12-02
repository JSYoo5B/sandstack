package network

import (
	"fmt"
	"strings"
	"unicode"
)

type booleanFilterError struct {
	value string
}

func (err booleanFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: '%s' cannot be converted to boolean.", err.value)
}

// Native boolean conversion validates every query value and retains the
// original text when reporting an invalid value.
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L29-L42
func parseNativeBooleanFilters(values []string) ([]bool, error) {
	var converted []bool
	for _, value := range values {
		// Python str.strip also strips these controls, unlike Go TrimSpace.
		// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224
		normalized := strings.TrimFunc(value, func(character rune) bool {
			return unicode.IsSpace(character) || (character >= '\u001c' && character <= '\u001f')
		})
		states, ok := parseBooleanFilters([]string{normalized})
		if !ok {
			return nil, booleanFilterError{value: value}
		}
		converted = append(converted, states[0])
	}
	return converted, nil
}
