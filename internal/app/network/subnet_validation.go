package network

import (
	"fmt"
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	maxSubnetNameservers = 5
	maxSubnetHostRoutes  = 20
)

type SubnetLimitError struct {
	Type     string
	SubnetID string
	Subject  string
	Limit    int
}

func (e *SubnetLimitError) Error() string {
	return fmt.Sprintf("Unable to complete operation for %s. The number of %s exceeds the limit %d.",
		e.SubnetID, e.Subject, e.Limit)
}

// SubnetInputError is a subnet specification that the plugin rejects as invalid input.
type SubnetInputError struct {
	Message string
}

func (e *SubnetInputError) Error() string { return "Invalid input for operation: " + e.Message + "." }

func invalidSubnetInput(format string, args ...any) error {
	return &SubnetInputError{Message: fmt.Sprintf(format, args...)}
}

func validateSubnetCreate(version int, prefix netip.Prefix, delegated bool, options SubnetCreate) error {
	if prefix.IsValid() {
		if err := checkSubnetIPVersion(version, prefix.String(), prefixIPVersion(prefix), "cidr"); err != nil {
			return err
		}
		if prefix.Addr() == netip.IPv6Unspecified() && !delegated {
			return invalidSubnetInput("IPv6 subnet '::' is not supported")
		}
		if options.EnableDHCP {
			if err := checkSubnetDHCPPrefix(prefix); err != nil {
				return err
			}
		}
	}
	if options.Gateway != nil && options.Gateway.IsValid() {
		if err := checkSubnetAddressVersion(version, *options.Gateway, "gateway_ip"); err != nil {
			return err
		}
		if prefix.IsValid() {
			if _, err := subnetGateway(prefix, options.Gateway); err != nil {
				return err
			}
		}
	}
	if err := checkSubnetAddresses("new subnet", version, options.DNSNameservers, options.HostRoutes); err != nil {
		return err
	}
	if version == 4 {
		if options.IPv6RAMode != "" {
			return invalidSubnetInput("ipv6_ra_mode is not valid when ip_version is 4")
		}
		if options.IPv6AddressMode != "" {
			return invalidSubnetInput("ipv6_address_mode is not valid when ip_version is 4")
		}
		return nil
	}
	return validateIPv6Modes(prefix, options)
}

func validateIPv6Modes(prefix netip.Prefix, options SubnetCreate) error {
	raMode, addressMode := options.IPv6RAMode, options.IPv6AddressMode
	if (raMode != "" || addressMode != "") && !options.EnableDHCP {
		return invalidSubnetInput("ipv6_ra_mode or ipv6_address_mode cannot be set when enable_dhcp is set to False")
	}
	if raMode != "" && addressMode != "" && raMode != addressMode {
		return invalidSubnetInput("ipv6_ra_mode set to '%s' with ipv6_address_mode set to '%s' is not valid. "+
			"If both attributes are set, they must be the same value", raMode, addressMode)
	}
	auto := isAutoAddressSubnet(domain.Subnet{IPv6RAMode: raMode, IPv6AddressMode: addressMode})
	if auto && prefix.IsValid() && prefix.Bits() != 64 {
		return invalidSubnetInput("Invalid CIDR %s for IPv6 address mode. "+
			"OpenStack uses the EUI-64 address format, which requires the prefix to be /64", prefix)
	}
	return nil
}

func validateSubnetUpdatePrefix(subnet domain.Subnet, changes SubnetUpdate) error {
	if subnet.CIDR.Addr() == netip.IPv6Unspecified() && !isDelegatedSubnet(subnet) {
		return invalidSubnetInput("IPv6 subnet '::' is not supported")
	}
	if changes.EnableDHCP != nil && *changes.EnableDHCP && !subnet.EnableDHCP {
		if err := checkSubnetDHCPPrefix(subnet.CIDR); err != nil {
			return err
		}
	}
	if changes.Gateway != nil && changes.Gateway.IsValid() {
		return checkSubnetAddressVersion(prefixIPVersion(subnet.CIDR), *changes.Gateway, "gateway_ip")
	}
	return nil
}

func validateSubnetUpdateAttributes(subnet domain.Subnet, changes SubnetUpdate) error {
	version := prefixIPVersion(subnet.CIDR)
	if err := checkSubnetAddresses(subnet.ID, version, changes.DNSNameservers, changes.HostRoutes); err != nil {
		return err
	}
	if changes.EnableDHCP != nil && !*changes.EnableDHCP &&
		(subnet.IPv6AddressMode != "" || subnet.IPv6RAMode != "") {
		return invalidSubnetInput("Cannot disable enable_dhcp with ipv6 attributes set")
	}
	return nil
}

func checkSubnetDHCPPrefix(prefix netip.Prefix) error {
	switch {
	case prefix.Bits() > prefix.Addr().BitLen()-2:
		return ErrSubnetDHCPIncompatible
	case prefix.Addr().IsMulticast():
		return invalidSubnetInput("Multicast IP subnet is not supported if enable_dhcp is True")
	case prefix.Addr().IsLoopback():
		return invalidSubnetInput("Loopback IP subnet is not supported if enable_dhcp is True")
	case prefix.Addr() == netip.IPv4Unspecified():
		return invalidSubnetInput("First IP '0.0.0.0' of network is not supported if enable_dhcp is True.")
	}
	return nil
}

func checkSubnetAddresses(
	subnetID string, version int, nameservers []netip.Addr, routes []domain.SubnetHostRoute,
) error {
	if len(nameservers) > maxSubnetNameservers {
		return &SubnetLimitError{
			Type: "DNSNameServersExhausted", SubnetID: subnetID, Subject: "DNS nameservers", Limit: maxSubnetNameservers,
		}
	}
	for _, address := range nameservers {
		if err := checkSubnetAddressVersion(version, address, "dns_nameserver"); err != nil {
			return err
		}
	}
	if len(routes) > maxSubnetHostRoutes {
		return &SubnetLimitError{
			Type: "HostRoutesExhausted", SubnetID: subnetID, Subject: "host routes", Limit: maxSubnetHostRoutes,
		}
	}
	for _, route := range routes {
		if err := checkSubnetAddressVersion(version, route.NextHop, "nexthop"); err != nil {
			return err
		}
		destination := route.Destination
		if err := checkSubnetIPVersion(version, destination.String(), prefixIPVersion(destination), "destination"); err != nil {
			return err
		}
	}
	return nil
}

func checkSubnetAddressVersion(version int, address netip.Addr, name string) error {
	return checkSubnetIPVersion(version, address.String(), prefixIPVersion(netip.PrefixFrom(address, 0)), name)
}

func checkSubnetIPVersion(version int, text string, actual int, name string) error {
	if actual != version {
		return invalidSubnetInput("%s '%s' does not match the ip_version '%d'", name, text, version)
	}
	return nil
}
