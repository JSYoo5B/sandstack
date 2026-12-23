package network

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrSubnetAllocationPool        = errors.New("allocation pool requires addresses of the subnet IP version in ascending order")
	ErrSubnetAllocationPoolBounds  = errors.New("allocation pool must be within the usable subnet address range")
	ErrSubnetAllocationPoolGateway = errors.New("allocation pool overlaps the subnet gateway")
	ErrSubnetAllocationPoolOverlap = errors.New("subnet allocation pools overlap")
)

// AllocationPoolError names the rejected pool the way Neutron prints it.
type AllocationPoolError struct {
	Kind    error
	Message string
}

func (e *AllocationPoolError) Error() string { return e.Message }
func (e *AllocationPoolError) Unwrap() error { return e.Kind }

func allocationPoolError(kind error, format string, args ...any) error {
	return &AllocationPoolError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func poolRange(pool domain.AllocationPool) string {
	return pool.Start.String() + "-" + pool.End.String()
}

func subnetAllocationPools(
	prefix netip.Prefix,
	gateway netip.Addr,
	requested []domain.AllocationPool,
) ([]domain.AllocationPool, error) {
	if len(requested) == 0 {
		return defaultAllocationPools(prefix, gateway), nil
	}
	pools, err := validateAllocationPools(prefix, requested)
	if err != nil {
		return nil, err
	}
	if err := validateGatewayOutsidePools(gateway, requested); err != nil {
		return nil, err
	}
	return pools, nil
}

func validateAllocationPools(prefix netip.Prefix, requested []domain.AllocationPool) ([]domain.AllocationPool, error) {
	first, last := subnetPoolBounds(prefix)
	for _, pool := range requested {
		if pool.Start.Is4() != pool.End.Is4() || pool.Start.Compare(pool.End) > 0 {
			return nil, allocationPoolError(ErrSubnetAllocationPool,
				"The allocation pool {'start': '%s', 'end': '%s'} is not valid.", pool.Start, pool.End)
		}
		if pool.Start.Is4() != prefix.Addr().Is4() {
			return nil, allocationPoolError(ErrSubnetAllocationPool, "The allocation pool %s is not valid.", poolRange(pool))
		}
		if pool.Start.Compare(first) < 0 || pool.End.Compare(last) > 0 {
			return nil, allocationPoolError(ErrSubnetAllocationPoolBounds,
				"The allocation pool %s spans beyond the subnet cidr %s.", poolRange(pool), prefix)
		}
	}
	for i, pool := range requested {
		for _, other := range requested[i+1:] {
			if pool.Start.Compare(other.End) <= 0 && other.Start.Compare(pool.End) <= 0 {
				return nil, allocationPoolError(ErrSubnetAllocationPoolOverlap,
					"Found overlapping allocation pools: %s %s for subnet %s.", poolRange(pool), poolRange(other), prefix)
			}
		}
	}
	pools := slices.Clone(requested)
	slices.SortFunc(pools, func(a, b domain.AllocationPool) int { return a.Start.Compare(b.Start) })
	return pools, nil
}

func validateGatewayOutsidePools(gateway netip.Addr, pools []domain.AllocationPool) error {
	if !gateway.IsValid() {
		return nil
	}
	for _, pool := range pools {
		if gateway.Compare(pool.Start) >= 0 && gateway.Compare(pool.End) <= 0 {
			return allocationPoolError(ErrSubnetAllocationPoolGateway,
				"Gateway ip %s conflicts with allocation pool %s.", gateway, poolRange(pool))
		}
	}
	return nil
}

func defaultAllocationPools(prefix netip.Prefix, gateway netip.Addr) []domain.AllocationPool {
	first, last := subnetPoolBounds(prefix)
	if !prefix.Contains(gateway) {
		return []domain.AllocationPool{{Start: first, End: last}}
	}
	pools := make([]domain.AllocationPool, 0, 2)
	if gateway.Compare(first) > 0 {
		pools = append(pools, domain.AllocationPool{Start: first, End: gateway.Prev()})
	}
	if gateway.Compare(last) < 0 {
		pools = append(pools, domain.AllocationPool{Start: gateway.Next(), End: last})
	}
	return pools
}

// Pool generation includes all addresses in IPv4 /31 and /32 and in IPv6 /128
// prefixes. Explicit fixed-address validation has different endpoint rules.
func subnetPoolBounds(prefix netip.Prefix) (netip.Addr, netip.Addr) {
	first, last := prefix.Addr(), lastAddress(prefix)
	if !first.Is4() {
		if first != last {
			first = first.Next()
		}
		return first, last
	}
	if prefix.Bits() <= 30 {
		return first.Next(), last.Prev()
	}
	return first, last
}
