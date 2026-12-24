package image

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

// The first capture is a quoted operand and the third is an unquoted operand.
var imageStringOperands = regexp.MustCompile(`"([^"\\]*(\\.[^"\\]*)*)",?|([^,]+),?|,`)

func isImageDate(value string) bool {
	_, err := isotime.Parse(value)
	return err == nil || errors.Is(err, isotime.ErrUTCOverflow)
}

// parseImageStringFilter reads a plain value or eq/in operands. A whole ISO
// 8601 date is a plain value although it contains colons.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L746-L819
func parseImageStringFilter(input string) (map[string]struct{}, error) {
	operator, value, explicit := strings.Cut(input, ":")
	switch {
	case !explicit || isImageDate(input):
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
