package image

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

var (
	byteRangePattern = regexp.MustCompile(`(?i)^bytes *= *(\d*) *- *(\d*)`)

	errInvalidRangeHeader = errors.New("Invalid Range header.")
)

// parseByteRange returns inclusive bounds as Glance derives them from a WebOb byte range.
func parseByteRange(value string, size int) (start, end int, err error) {
	match := byteRangePattern.FindStringSubmatch(value)
	if match == nil || (match[1] == "" && match[2] == "") {
		return 0, 0, errInvalidRangeHeader
	}
	first, last := match[1], match[2]
	if first == "" {
		if size == 0 {
			return 0, 0, startPositionError(size)
		}
		suffix := boundedRangeNumber(last)
		if suffix > 0 && suffix < size {
			start = size - suffix
		}
		return start, size - 1, nil
	}
	start = boundedRangeNumber(first)
	end = size - 1
	if last != "" {
		stop := boundedRangeNumber(last)
		if start > stop {
			return 0, 0, errInvalidRangeHeader
		}
		end = min(stop, size-1)
	}
	if start >= size {
		return 0, 0, startPositionError(size)
	}
	return start, end, nil
}

func startPositionError(size int) error {
	return fmt.Errorf("Invalid start position in Range header. "+
		"Start position MUST be in the inclusive range [0, %d].", size-1)
}

func boundedRangeNumber(text string) int {
	n, err := strconv.ParseUint(text, 10, 63)
	if err != nil {
		return math.MaxInt64
	}
	return int(n)
}
