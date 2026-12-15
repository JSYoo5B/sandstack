package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
)

func parseIPAddressValue(value json.RawMessage) (netip.Addr, string) {
	var text string
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &text) != nil {
		return netip.Addr{}, fmt.Sprintf("'%s' is not a valid IP address", pythonText(value))
	}
	notValid := fmt.Sprintf("'%s' is not a valid IP address", text)
	if strings.ContainsFunc(text, unicode.IsSpace) {
		return netip.Addr{}, notValid
	}
	if !strings.Contains(text, ":") {
		octets := strings.Split(text, ".")
		if len(octets) != 4 {
			return netip.Addr{}, notValid
		}
		canonical := make([]string, len(octets))
		for i, octet := range octets {
			number, err := strconv.ParseUint(octet, 10, 8)
			if err != nil || octet == "" || octet[0] == '+' {
				return netip.Addr{}, notValid
			}
			canonical[i] = strconv.FormatUint(number, 10)
		}
		if recommended := strings.Join(canonical, "."); recommended != text {
			return netip.Addr{}, fmt.Sprintf("'%s' is not an accepted IP address, '%s' is recommended", text, recommended)
		}
	}
	address, err := netip.ParseAddr(text)
	if err != nil || address.Zone() != "" {
		return netip.Addr{}, notValid
	}
	return address, ""
}
