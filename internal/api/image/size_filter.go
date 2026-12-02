package image

import (
	"errors"
	"math/big"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var errImageSizeFilter = errors.New("Unable to filter on a range with a non-numeric value.")

// Size bounds use integer conversion without nonnegative or cross-bound checks.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L540
func parseImageSizeFilter(value string) (*big.Int, error) {
	converted, ok := integers.Parse(value)
	if !ok {
		return nil, errImageSizeFilter
	}
	bound, ok := new(big.Int).SetString(converted, 10)
	if !ok {
		return nil, errImageSizeFilter
	}
	return bound, nil
}
