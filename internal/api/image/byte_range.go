package image

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

var (
	byteRangePattern = regexp.MustCompile(`(?i)^bytes *= *(\d*) *- *(\d*)`)

	contentRangePattern = regexp.MustCompile(`^bytes (?:(\d+)-(\d+)|[*])/(?:(\d+)|[*])`)

	errInvalidRangeHeader        = errors.New("Invalid Range header.")
	errInvalidContentRangeHeader = errors.New("Invalid Content-Range header.")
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

// parseContentRange returns inclusive bounds from a legacy Content-Range
// request header. A range of "*" or an image without a size fails in Glance.
func parseContentRange(value string, state app.DownloadState) (start, end int, err error) {
	match := contentRangePattern.FindStringSubmatch(value)
	if match == nil {
		return 0, 0, errInvalidContentRangeHeader
	}
	if match[1] == "" {
		return 0, 0, errImageServer
	}
	start, stop := boundedRangeNumber(match[1]), boundedRangeNumber(match[2])
	if stop < math.MaxInt64 {
		stop++
	}
	length, bounded := 0, match[3] != ""
	if bounded {
		length = boundedRangeNumber(match[3])
	}
	if start >= stop || bounded && (stop > length || start >= length) {
		return 0, 0, errInvalidContentRangeHeader
	}
	if !state.Sized {
		return 0, 0, errImageServer
	}
	if !bounded && stop > state.Size {
		return 0, 0, fmt.Errorf("Invalid stop position in Content-Range header. "+
			"The stop position MUST be in the inclusive range [0, %d].", state.Size-1)
	}
	if start >= state.Size {
		return 0, 0, fmt.Errorf("Invalid start position in Content-Range header. "+
			"Start position MUST be in the inclusive range [0, %d].", state.Size-1)
	}
	return start, stop - 1, nil
}
