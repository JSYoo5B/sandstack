package volume

import (
	"errors"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

func parseVolumeListOffset(value string) (int, error) {
	canonical, valid := integers.Parse(value)
	if !valid {
		return 0, errors.New("offset must be an integer")
	}
	if strings.HasPrefix(canonical, "-") {
		return 0, errors.New("offset must be >= 0")
	}
	offset, err := strconv.ParseUint(canonical, 10, 31)
	if err != nil {
		return 0, errors.New("offset must be <= 2147483647")
	}
	return int(offset), nil
}
