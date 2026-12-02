package image

import "errors"

var errImageIDFilter = errors.New("the image ID filter must use equality or a valid in list")

func parseImageIDFilter(input string) (map[string]struct{}, error) {
	ids, err := parseImageStringFilter(input)
	if err != nil {
		return nil, errImageIDFilter
	}
	return ids, nil
}
