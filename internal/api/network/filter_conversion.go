package network

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// filterConverters holds the filters whose values Neutron converts.
type filterConverters map[string]func(values []string) error

var (
	networkFilterConverters = filterConverters{
		"admin_state_up":            checkBooleanFilter,
		"shared":                    checkBooleanFilter,
		"router:external":           checkBooleanFilter,
		"is_default":                checkBooleanFilter,
		vlanTransparentField:        checkBooleanFilter,
		qinqField:                   checkBooleanFilter,
		"mtu":                       checkIntegerFilter,
		providerSegmentationIDField: checkIntegerFilter,
	}
	subnetFilterConverters = filterConverters{
		"ip_version":      checkIntegerFilter,
		"cidr":            checkCIDRFilter,
		"enable_dhcp":     checkBooleanFilter,
		"shared":          checkBooleanFilter,
		"router:external": checkBooleanFilter,
	}
	portFilterConverters = filterConverters{
		"admin_state_up": checkBooleanFilter,
		"fixed_ips": func(entries []string) error {
			err := parseFixedIPsFilter(entries, &app.PortListFilter{})
			if _, malformed := err.(fixedIPsFilterError); malformed {
				return err
			}
			return nil
		},
	}
	// Neutron leaves the ip_version of a subnet pool filter unconverted.
	subnetPoolFilterConverters = filterConverters{
		"default_quota":     checkIntegerFilter,
		"default_prefixlen": checkIntegerFilter,
		"min_prefixlen":     checkIntegerFilter,
		"max_prefixlen":     checkIntegerFilter,
		"shared":            checkBooleanFilter,
		"is_default":        checkBooleanFilter,
	}
	addressScopeFilterConverters = filterConverters{
		"ip_version": checkIntegerFilter,
		"shared":     checkBooleanFilter,
	}
)

// rejectFilters converts the values in query order before it names the invalid
// keys, so a value that cannot be converted is refused first.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L102-L123
func rejectFilters(w http.ResponseWriter, rawQuery string, converters filterConverters, filters ...string) bool {
	query := webob.Query(rawQuery)
	for _, key := range webob.QueryNames(rawQuery) {
		convert, found := converters[key]
		if !found {
			continue
		}
		if err := convert(query[key]); err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			return true
		}
	}
	return rejectInvalidFilters(w, rawQuery, filters...)
}

func checkBooleanFilter(values []string) error {
	_, err := parseNativeBooleanFilters(values)
	return err
}

type integerFilterError struct{ value string }

func (err integerFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", err.value)
}

func checkIntegerFilter(values []string) error {
	for _, value := range values {
		if _, ok := integers.Parse(value); !ok {
			return integerFilterError{value: value}
		}
	}
	return nil
}

// canonicalIntegers keeps a value that is not an integer, which matches nothing.
func canonicalIntegers(values []string) []string {
	converted := slices.Clone(values)
	for i, value := range converted {
		if canonical, ok := integers.Parse(value); ok {
			converted[i] = canonical
		}
	}
	return converted
}

func checkCIDRFilter(values []string) error {
	_, err := parseCIDRFilters(values)
	return err
}

type cidrFilterError struct{ value string }

func (err cidrFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: %s is not in a CIDR format.", err.value)
}

// parseCIDRFilters reads the CIDRs as netaddr does and drops their host bits.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L229-L244
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_common.py#L317-L327
func parseCIDRFilters(values []string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, value := range values {
		text, length, hasLength := strings.Cut(value, "/")
		address, err := netip.ParseAddr(text)
		if err != nil || address.Zone() != "" {
			return nil, cidrFilterError{value: value}
		}
		bits, ok := address.BitLen(), true
		if hasLength {
			bits, ok = networkLength(address, length)
		}
		prefix := netip.PrefixFrom(address, bits)
		if !ok || !prefix.IsValid() {
			return nil, cidrFilterError{value: value}
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// networkLength reads a prefix length, a netmask, or a host mask.
// https://github.com/netaddr/netaddr/blob/1.3.0/netaddr/ip/__init__.py#L905-L923
func networkLength(address netip.Addr, text string) (int, bool) {
	if number, ok := integers.Parse(text); ok {
		bits, err := strconv.Atoi(number)
		return bits, err == nil && bits >= 0 && bits <= address.BitLen()
	}
	mask, err := netip.ParseAddr(text)
	if err != nil || mask.Zone() != "" || mask.BitLen() != address.BitLen() {
		return 0, false
	}
	inverted := mask.AsSlice()
	for i := range inverted {
		inverted[i] = ^inverted[i]
	}
	hostMask, _ := netip.AddrFromSlice(inverted)
	for _, candidate := range []netip.Addr{mask, hostMask} {
		if bits, ok := netmaskLength(candidate); ok {
			return bits, true
		}
	}
	return 0, false
}

func netmaskLength(mask netip.Addr) (int, bool) {
	var bits int
	var ended bool
	for _, octet := range mask.AsSlice() {
		for shift := 7; shift >= 0; shift-- {
			set := octet>>shift&1 == 1
			if set && ended {
				return 0, false
			}
			if set {
				bits++
			} else {
				ended = true
			}
		}
	}
	return bits, true
}

// canonicalAddresses rewrites IPv6 addresses and keeps every other value.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L205-L226
func canonicalAddresses(values []string) []string {
	converted := slices.Clone(values)
	for i, value := range converted {
		if address, err := netip.ParseAddr(value); err == nil && address.Is6() && address.Zone() == "" {
			converted[i] = address.String()
		}
	}
	return converted
}

// rejectSharedSort refuses a sort key that Neutron's schema accepts but its
// database model does not hold.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/utils.py#L32-L59
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models_v2.py#L289-L295
func rejectSharedSort(w http.ResponseWriter, sorts []app.SortKey, table string) bool {
	if !slices.ContainsFunc(sorts, func(sort app.SortKey) bool { return sort.Field == "shared" }) {
		return false
	}
	writeError(w, http.StatusBadRequest, "BadRequest",
		"Bad "+table+" request: 'shared' is an invalid attribute for sort key.")
	return true
}
