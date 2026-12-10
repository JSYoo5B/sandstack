package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

type portMACRequestError struct{ value string }

func (e portMACRequestError) Error() string {
	return fmt.Sprintf("Invalid input for mac_address. Reason: '%s' is not a valid MAC address.", e.value)
}

type portMACConversionError struct{}

func (portMACConversionError) Error() string { return "MAC address conversion failed" }

// parseCreatePortMAC follows the sanitizer before body validation. EUI64 inputs
// that fit 48 bits render successfully with the requested EUI48 dialect; larger
// values raise IndexError upstream, rather than returning a validation reason.
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/converters.py#L356-L372
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/eui/__init__.py#L330-L427
func parseCreatePortMAC(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		empty := ""
		return &empty, nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, portMACConversionError{}
	}
	switch input := value.(type) {
	case string:
		return parseCreatePortMACString(input)
	case bool:
		if input {
			return validatedCreatePortMAC(1)
		}
		return validatedCreatePortMAC(0)
	case json.Number:
		if strings.ContainsAny(string(input), ".eE") {
			return nil, portMACConversionError{}
		}
		number, ok := new(big.Int).SetString(string(input), 10)
		if !ok || number.Sign() < 0 || number.BitLen() > 48 {
			return nil, portMACConversionError{}
		}
		return validatedCreatePortMAC(number.Uint64())
	default:
		return nil, portMACConversionError{}
	}
}

func parseCreatePortMACString(value string) (*string, error) {
	// No formatted EUI is this long; Python rejects a decimal conversion
	// exceeding its default digit guard even when leading zeros fit uint64.
	if countCreateMACDigits(value) > 4300 {
		return nil, portMACRequestError{value: value}
	}
	// The existing filter helper covers all nine EUI48 formatted forms and
	// ASCII decimal48. Its invalid-input passthrough is validated below.
	normalized := normalizePortMACFilter(value)
	if len(normalized) == 17 && normalized[2] == ':' && normalized[5] == ':' &&
		normalized[8] == ':' && normalized[11] == ':' && normalized[14] == ':' {
		compact := strings.ReplaceAll(normalized, ":", "")
		if isMACHexWord(compact) {
			address, _ := strconv.ParseUint(compact, 16, 48)
			return validatedCreatePortMAC(address)
		}
	}
	decimal, numeric := integers.Parse(value)
	var number *big.Int
	if numeric {
		number, _ = new(big.Int).SetString(decimal, 10)
		if number.Sign() >= 0 && number.BitLen() <= 48 {
			return validatedCreatePortMAC(number.Uint64())
		}
	}
	if address, ok := parseCreatePortEUI64(value); ok {
		if address>>48 != 0 {
			return nil, portMACConversionError{}
		}
		return validatedCreatePortMAC(address)
	}
	if numeric && number.Sign() >= 0 && number.BitLen() <= 64 {
		return nil, portMACConversionError{}
	}
	return nil, portMACRequestError{value: value}
}

func countCreateMACDigits(value string) int {
	count := 0
	for _, character := range strings.TrimSpace(value) {
		if character != '_' && character != '+' && character != '-' &&
			!strings.ContainsRune(" \t\n\r\v\f", character) {
			count++
		}
	}
	return count
}

func parseCreatePortEUI64(value string) (uint64, bool) {
	formatted := strings.TrimSuffix(value, "\n")
	for _, form := range []struct {
		separator    string
		words, width int
	}{{":", 8, 2}, {"-", 8, 2}, {":", 4, 4}, {"-", 4, 4}, {".", 4, 4}} {
		words := strings.Split(formatted, form.separator)
		if len(words) != form.words {
			continue
		}
		var address uint64
		valid := true
		for _, word := range words {
			if len(word) < 1 || len(word) > form.width || !isMACHexWord(word) {
				valid = false
				break
			}
			number, _ := strconv.ParseUint(word, 16, form.width*4)
			address = address<<uint(form.width*4) | number
		}
		if valid {
			return address, true
		}
	}
	if len(formatted) == 16 && isMACHexWord(formatted) {
		address, _ := strconv.ParseUint(formatted, 16, 64)
		return address, true
	}
	return 0, false
}

func validatedCreatePortMAC(address uint64) (*string, error) {
	canonical := formatMACFilter(address)
	if address == 0 || address == 0xffffffffffff {
		return nil, portMACRequestError{value: canonical}
	}
	return &canonical, nil
}
