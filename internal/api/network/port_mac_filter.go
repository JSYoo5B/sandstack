package network

import (
	"net"
	"strconv"
	"strings"
)

// normalizePortMACFilter implements the supported EUI48 query formats. Unlike
// request-body validation, the native query converter preserves invalid input.
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/strategy/eui48.py#L116-L197
func normalizePortMACFilter(value string) string {
	formatted := strings.TrimSuffix(value, "\n")
	for _, form := range []struct {
		separator string
		words     int
		minimum   int
		maximum   int
	}{
		{":", 6, 1, 2}, {"-", 6, 1, 2},
		{":", 3, 1, 4}, {"-", 3, 1, 4}, {".", 3, 1, 4},
		{"-", 2, 5, 6}, {":", 2, 5, 6},
	} {
		words := strings.Split(formatted, form.separator)
		if len(words) != form.words {
			continue
		}
		var address uint64
		valid := true
		for _, word := range words {
			if len(word) < form.minimum || len(word) > form.maximum || !isMACHexWord(word) {
				valid = false
				break
			}
			number, _ := strconv.ParseUint(word, 16, form.maximum*4)
			address = address<<(form.maximum*4) | number
		}
		if valid {
			return formatMACFilter(address)
		}
	}
	if (len(formatted) == 11 || len(formatted) == 12) && isMACHexWord(formatted) {
		address, _ := strconv.ParseUint(formatted, 16, 48)
		return formatMACFilter(address)
	}

	// Native EUI parsing tries formatted hexadecimal before integer conversion.
	// This subset supports ASCII decimal syntax, including Python's separators.
	decimal := strings.Trim(value, " \t\n\r\v\f")
	negative := strings.HasPrefix(decimal, "-")
	if strings.HasPrefix(decimal, "+") || negative {
		decimal = decimal[1:]
	}
	if decimal == "" {
		return value
	}
	for i := range len(decimal) {
		if decimal[i] >= '0' && decimal[i] <= '9' {
			continue
		}
		if decimal[i] != '_' || i == 0 || i == len(decimal)-1 ||
			decimal[i-1] < '0' || decimal[i-1] > '9' || decimal[i+1] < '0' || decimal[i+1] > '9' {
			return value
		}
	}
	address, err := strconv.ParseUint(strings.ReplaceAll(decimal, "_", ""), 10, 48)
	if err != nil || (negative && address != 0) {
		return value
	}
	return formatMACFilter(address)
}

func isMACHexWord(word string) bool {
	for i := range len(word) {
		character := word[i]
		if !((character >= '0' && character <= '9') ||
			(character >= 'a' && character <= 'f') || (character >= 'A' && character <= 'F')) {
			return false
		}
	}
	return word != ""
}

func formatMACFilter(address uint64) string {
	return net.HardwareAddr{
		byte(address >> 40), byte(address >> 32), byte(address >> 24),
		byte(address >> 16), byte(address >> 8), byte(address),
	}.String()
}
