package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrRouterHARequired = errors.New("the OVN provider does not support ha=False")
	ErrFlavoredRouterHA = errors.New("ha cannot change on a flavored router")
)

// checkRouterHA refuses ha=False, which the mandatory OVN HA flag rules out.
func checkRouterHA(router domain.Router, ha *bool) error {
	switch {
	case ha == nil || *ha:
		return nil
	case router.FlavorID != nil:
		return ErrFlavoredRouterHA
	default:
		return ErrRouterHARequired
	}
}
