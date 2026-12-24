package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const maxAllowedAddressPairs = 10

var (
	errAddressPairsExhausted = fmt.Errorf(
		"The number of allowed address pair exceeds the maximum %d.", maxAllowedAddressPairs,
	)
	errAddressPairMissingIP    = errors.New("AllowedAddressPair must contain ip_address")
	errDuplicateAddressPair    = errors.New("duplicate address pair in request")
	errAddressPairUnreadableIP = errors.New("Request Failed: internal server error while processing your request.")
)

type addressPairError string

func (e addressPairError) Error() string { return string(e) }

func invalidAddressPair(format string, values ...any) error {
	return addressPairError(fmt.Sprintf(format, values...))
}

type duplicateAddressPairRequestError struct{ pair domain.AddressPair }

func (e duplicateAddressPairRequestError) Error() string {
	return duplicateAddressPairMessage(e.pair)
}

func (e duplicateAddressPairRequestError) Unwrap() error { return errDuplicateAddressPair }

// Raw validation reports Python None for an omitted MAC. The application
// duplicate check supplies the resolved MAC after port-address inheritance.
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/allowedaddresspairs.py#L28-L30
func duplicateAddressPairMessage(pair domain.AddressPair) string {
	mac := pair.MACAddress
	if mac == "" {
		mac = "None"
	}
	return fmt.Sprintf("Request contains duplicate address pair: mac_address %s ip_address %s.", mac, pair.IPAddress)
}

var (
	ipv4Multicast = netip.MustParsePrefix("224.0.0.0/4")
	ipv6Multicast = netip.MustParsePrefix("ff00::/8")
)

func parsePortSecurityEnabled(value json.RawMessage) (*bool, error) {
	if value == nil {
		return nil, nil
	}
	return parseBooleanAttribute(value)
}

func parseAllowedAddressPairs(value json.RawMessage) (*[]domain.AddressPair, error) {
	if value == nil {
		return nil, nil
	}
	pairs := []domain.AddressPair{}
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return &pairs, nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(value, &entries) != nil || entries == nil {
		return nil, invalidAddressPair("Allowed address pairs must be a list.")
	}
	if len(entries) > maxAllowedAddressPairs {
		return nil, errAddressPairsExhausted
	}
	for _, entry := range entries {
		pair, err := parseAddressPair(entry, pairs)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, pair)
	}
	return &pairs, nil
}

func parseAddressPair(entry json.RawMessage, previous []domain.AddressPair) (domain.AddressPair, error) {
	fields, err := readObject(entry)
	if err != nil {
		return domain.AddressPair{}, invalidAddressPair(
			"Invalid input for allowed_address_pairs. Reason: '%s' is not a dictionary.", pythonText(entry))
	}
	var pair domain.AddressPair
	if value, ok := fields["mac_address"]; ok {
		if !decodeCreateField(value, &pair.MACAddress) || !validPairMAC(pair.MACAddress) {
			return domain.AddressPair{}, invalidAddressPair("'%s' is not a valid MAC address", pythonText(value))
		}
	}
	value, ok := fields["ip_address"]
	if !ok {
		return domain.AddressPair{}, errAddressPairMissingIP
	}
	if !decodeCreateField(value, &pair.IPAddress) {
		return domain.AddressPair{}, errAddressPairUnreadableIP
	}
	if slices.Contains(previous, pair) {
		return domain.AddressPair{}, duplicateAddressPairRequestError{pair: pair}
	}
	for field := range fields {
		if field != "mac_address" && field != "ip_address" {
			return domain.AddressPair{}, invalidAddressPair("Unrecognized attribute(s) '%s'", field)
		}
	}
	if err := validatePairAddress(pair.IPAddress); err != nil {
		return domain.AddressPair{}, err
	}
	if pair.MACAddress != "" && multicastMAC(pair.MACAddress) {
		return domain.AddressPair{}, invalidAddressPair(
			"MAC address %s is a multicast address, which is not supported.", pair.MACAddress)
	}
	return pair, nil
}

func validPairMAC(text string) bool {
	mac, err := net.ParseMAC(text)
	if err != nil || len(mac) != 6 {
		return false
	}
	return !bytes.Equal(mac, make(net.HardwareAddr, 6)) &&
		!bytes.Equal(mac, net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
}

func multicastMAC(text string) bool {
	mac, err := net.ParseMAC(text)
	return err == nil && mac[0]&0x01 != 0
}

func validatePairAddress(text string) error {
	if strings.Contains(text, "/") {
		prefix, err := netip.ParsePrefix(text)
		if err != nil || (prefix.Addr().Is4() && prefix.String() != text) {
			return invalidAddressPair("'%s' is not a valid IP subnet", text)
		}
		if overlapsMulticast(prefix) {
			return invalidAddressPair("Subnet %s overlaps with multicast range, which is not supported.", text)
		}
		return nil
	}
	encoded, err := json.Marshal(text)
	if err != nil {
		return err
	}
	address, message := parseIPAddressValue(encoded)
	if message != "" {
		return addressPairError(message)
	}
	if address.IsMulticast() {
		return invalidAddressPair("IP %s is a multicast address, which is not supported.", text)
	}
	return nil
}

func overlapsMulticast(prefix netip.Prefix) bool {
	multicast := ipv6Multicast
	if prefix.Addr().Is4() {
		if prefix.Bits() == 0 {
			return false
		}
		multicast = ipv4Multicast
	}
	bits := min(prefix.Bits(), multicast.Bits())
	ours, _ := prefix.Addr().Prefix(bits)
	theirs, _ := multicast.Addr().Prefix(bits)
	return ours == theirs
}
