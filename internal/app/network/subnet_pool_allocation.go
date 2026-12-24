package network

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrSubnetPoolQuotaExceeded     = errors.New("per-project subnet pool prefix quota exceeded")
	ErrNetworkSubnetPoolAffinity   = errors.New("subnets on one network must come from the same subnet pool")
	errSubnetPoolNoCIDR            = "a subnetpool must be specified in the absence of a cidr"
	errSubnetPoolCIDRAndPrefixLen  = "cidr and prefixlen must not be supplied together"
	errSubnetPoolDefaultAndID      = "subnetpool_id and use_default_subnetpool cannot both be specified"
	errSubnetPoolAllocationPools   = "allocation_pools allowed only for specific subnet requests."
	errSubnetPoolInsufficientSpace = "Insufficient prefix space to allocate subnet size /%d"
	errSubnetPoolSpecificPrefix    = "Cannot allocate requested subnet from the available set of prefixes"
)

type SubnetRequestError struct {
	Message string
}

func (e *SubnetRequestError) Error() string { return e.Message }

type SubnetPoolLookupError struct {
	SubnetPoolID string
}

func (e *SubnetPoolLookupError) Error() string { return ErrSubnetPoolNotFound.Error() }
func (e *SubnetPoolLookupError) Unwrap() error { return ErrSubnetPoolNotFound }

type SubnetPrefixLengthError struct {
	PrefixLen int
	Bound     int
	Minimum   bool
}

func (e *SubnetPrefixLengthError) Error() string {
	return "subnet prefix length outside the pool bounds"
}

type SubnetAllocationError struct {
	Reason string
}

func (e *SubnetAllocationError) Error() string { return "Failed to allocate subnet: " + e.Reason + "." }

func (s *Service) requestedSubnetPoolLocked(options SubnetCreate) (string, error) {
	if options.UseDefaultSubnetPool && options.SubnetPoolID != "" {
		return "", &SubnetRequestError{Message: errSubnetPoolDefaultAndID}
	}
	if options.SubnetPoolID != "" || !options.UseDefaultSubnetPool {
		return options.SubnetPoolID, nil
	}
	version := options.IPVersion
	if options.CIDR.IsValid() {
		version = prefixIPVersion(options.CIDR)
	}
	pool, found := s.defaultSubnetPoolLocked(options.Caller, version)
	if !found {
		return "", &SubnetRequestError{Message: "No default subnetpool found for IPv" + strconv.Itoa(version)}
	}
	return pool.ID, nil
}

func (s *Service) allocateFromSubnetPoolLocked(
	poolID string, options SubnetCreate,
) (netip.Prefix, error) {
	pool, ok := s.subnetPools[poolID]
	if !ok || !(options.Caller.Admin || s.visibleSubnetPool(pool, options.Caller.ProjectID)) {
		return netip.Prefix{}, &SubnetPoolLookupError{SubnetPoolID: poolID}
	}
	if options.IPVersion != pool.IPVersion {
		return netip.Prefix{}, &SubnetRequestError{Message: fmt.Sprintf(
			"Cannot allocate IPv%d subnet from IPv%d subnet pool", options.IPVersion, pool.IPVersion)}
	}
	cidr := options.CIDR
	if !cidr.IsValid() && options.Gateway != nil && options.Gateway.IsValid() {
		cidr = netip.PrefixFrom(*options.Gateway, valueOr(options.PrefixLen, pool.DefaultPrefixLen)).Masked()
	}
	prefixLen := valueOr(options.PrefixLen, pool.DefaultPrefixLen)
	if cidr.IsValid() {
		prefixLen = cidr.Bits()
	}
	if prefixLen > pool.MaxPrefixLen {
		return netip.Prefix{}, &SubnetPrefixLengthError{PrefixLen: prefixLen, Bound: pool.MaxPrefixLen}
	}
	if prefixLen < pool.MinPrefixLen {
		return netip.Prefix{}, &SubnetPrefixLengthError{PrefixLen: prefixLen, Bound: pool.MinPrefixLen, Minimum: true}
	}
	if err := s.checkSubnetPoolPrefixQuotaLocked(pool, prefixLen); err != nil {
		return netip.Prefix{}, err
	}
	var allocated []netip.Prefix
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == pool.ID {
			allocated = append(allocated, subnet.CIDR)
		}
	}
	available := subtractPrefixes(pool.Prefixes, allocated)
	sortPrefixesByLength(available)
	if cidr.IsValid() {
		for _, block := range available {
			if block.Bits() <= cidr.Bits() && block.Contains(cidr.Addr()) {
				return cidr, nil
			}
		}
		return netip.Prefix{}, &SubnetAllocationError{Reason: errSubnetPoolSpecificPrefix}
	}
	for _, block := range available {
		if prefixLen >= block.Bits() {
			return netip.PrefixFrom(block.Addr(), prefixLen), nil
		}
	}
	return netip.Prefix{}, &SubnetAllocationError{Reason: fmt.Sprintf(errSubnetPoolInsufficientSpace, prefixLen)}
}

func (s *Service) checkSubnetPoolPrefixQuotaLocked(pool domain.SubnetPool, prefixLen int) error {
	if pool.DefaultQuota == nil || *pool.DefaultQuota == 0 {
		return nil
	}
	unit := 32
	if pool.IPVersion == 6 {
		unit = 64
	}
	used := 0.0
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == pool.ID && subnet.ProjectID == pool.ProjectID {
			used += math.Pow(2, float64(unit-subnet.CIDR.Bits()))
		}
	}
	if used+math.Pow(2, float64(unit-prefixLen)) > float64(*pool.DefaultQuota) {
		return ErrSubnetPoolQuotaExceeded
	}
	return nil
}

func (s *Service) checkNetworkSubnetPoolsLocked(network domain.Network, version int, poolID string) error {
	scope := s.networkAddressScopeLocked(network.ID, version)
	pool, hasPool := s.subnetPools[poolID]
	hasPool = hasPool || poolID == domain.PrefixDelegationPoolID
	if scope != "" && hasPool && pool.AddressScopeID != scope {
		return ErrNetworkAddressScopeAffinity
	}
	for _, subnetID := range network.SubnetIDs {
		subnet := s.subnets[subnetID]
		if prefixIPVersion(subnet.CIDR) != version {
			continue
		}
		if hasPool && subnet.SubnetPoolID != poolID && scope == "" {
			return ErrNetworkSubnetPoolAffinity
		}
		if !hasPool && subnet.SubnetPoolID != "" {
			return ErrNetworkSubnetPoolAffinity
		}
	}
	return nil
}
