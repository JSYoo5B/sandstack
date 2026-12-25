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

// optionalBooleanError reports a value that Neutron's convert_to_boolean_if_not_none
// refuses, which repeats the message of the boolean converter it calls.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L45-L58
func optionalBooleanError(value string) *resourceRequestError {
	return invalidResourceInput("Failed to convert '%s' to boolean: %s", value, booleanFilterError{value: value})
}

func parseOptionalBooleanFilters(values []string) ([]bool, error) {
	states, err := parseNativeBooleanFilters(values)
	if refused, ok := err.(booleanFilterError); ok {
		return nil, optionalBooleanError(refused.value)
	}
	return states, err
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
