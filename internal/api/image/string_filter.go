package image

import (
	"fmt"
	"regexp"
	"strings"
)

// The first capture is a quoted operand and the third is an unquoted operand.
var imageStringOperands = regexp.MustCompile(`"([^"\\]*(\\.[^"\\]*)*)",?|([^,]+),?|,`)

// parseImageStringFilter supports ordinary scalar values and explicit eq/in
// operands. Implicit ISO8601 date-like operands are outside this subset.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
func parseImageStringFilter(input string) (map[string]struct{}, error) {
	operator, value, explicit := strings.Cut(input, ":")
	switch {
	case !explicit:
		return map[string]struct{}{input: {}}, nil
	case operator == "eq":
		return map[string]struct{}{value: {}}, nil
	case operator != "in":
		return nil, fmt.Errorf("Unable to filter by unknown operator '%s'.", operator)
	}

	quoted := false
	for index, character := range value {
		if character != '"' || (index > 0 && value[index-1] == '\\') {
			continue
		}
		if quoted {
			if index+1 < len(value) && value[index+1] != ',' {
				return nil, fmt.Errorf(
					"Invalid filter value %s. There is no comma after closing quotation mark.", value,
				)
			}
		} else if index > 0 && value[index-1] != ',' {
			return nil, fmt.Errorf(
				"Invalid filter value %s. There is no comma before opening quotation mark.", value,
			)
		}
		quoted = !quoted
	}
	if quoted {
		return nil, fmt.Errorf("Invalid filter value %s. The quote is not closed.", value)
	}

	values := make(map[string]struct{})
	for _, operand := range imageStringOperands.FindAllStringSubmatch(value, -1) {
		value := operand[1]
		if value == "" {
			value = operand[3]
		}
		values[value] = struct{}{}
	}
	return values, nil
}
