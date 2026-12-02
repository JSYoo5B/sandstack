package network

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// parseRemoteIPFilter supports unzoned IP addresses and numeric CIDR lengths.
// Like netaddr.IPNetwork's string conversion, it retains address host bits.
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L188-L195
func parseRemoteIPFilter(value string) (netip.Prefix, *neutronError) {
	if value == "" {
		// Native collection conversion turns None into a nonmatching string;
		// the application excludes null peers for this invalid-prefix sentinel.
		return netip.Prefix{}, nil
	}
	invalid := &neutronError{
		Type:    "InvalidCIDR",
		Message: fmt.Sprintf("Invalid CIDR %s given as IP prefix.", value),
	}
	addressText, lengthText, hasLength := strings.Cut(value, "/")
	address, err := netip.ParseAddr(addressText)
	if err != nil || address.Zone() != "" {
		return netip.Prefix{}, invalid
	}
	length := address.BitLen()
	if hasLength {
		converted, ok := integers.Parse(lengthText)
		if !ok {
			return netip.Prefix{}, invalid
		}
		length, err = strconv.Atoi(converted)
		if err != nil || length < 0 || length > address.BitLen() {
			return netip.Prefix{}, invalid
		}
	}
	return netip.PrefixFrom(address, length), nil
}
