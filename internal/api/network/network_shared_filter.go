package network

import (
	"fmt"
	"strings"
	"unicode"
)

type sharedFilterError struct {
	value string
}

func (err sharedFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: '%s' cannot be converted to boolean.", err.value)
}

// Native network RBAC filtering selects with the first shared value, but the
// query converter validates every value before the collection is queried.
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L253-L288
func parseSharedFilter(values []string) (*bool, error) {
	if len(values) == 0 {
		return nil, nil
	}
	var first bool
	for index, value := range values {
		// oslo.utils uses Python str.strip, which also strips these controls.
		// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224
		normalized := strings.TrimFunc(value, func(character rune) bool {
			return unicode.IsSpace(character) || (character >= '\u001c' && character <= '\u001f')
		})
		states, ok := parseBooleanFilters([]string{normalized})
		if !ok {
			return nil, sharedFilterError{value: value}
		}
		if index == 0 {
			first = states[0]
		}
	}
	return &first, nil
}
