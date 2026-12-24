package dns

import (
	"encoding/base64"
	"encoding/binary"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Keys of the service parameters that SVCB and HTTPS records carry.
//
// https://github.com/rthalley/dnspython/blob/v2.9.2/dns/rdtypes/svcbbase.py
const (
	parameterMandatory     = 0
	parameterALPN          = 1
	parameterNoDefaultALPN = 2
	parameterPort          = 3
	parameterIPv4Hint      = 4
	parameterECH           = 5
	parameterIPv6Hint      = 6
	parameterOHTTP         = 8
	parameterDocPath       = 10
)

var parameterNames = map[uint16]string{
	parameterMandatory: "mandatory", parameterALPN: "alpn", parameterNoDefaultALPN: "no-default-alpn",
	parameterPort: "port", parameterIPv4Hint: "ipv4hint", parameterECH: "ech", parameterIPv6Hint: "ipv6hint",
	7: "dohpath", parameterOHTTP: "ohttp", parameterDocPath: "docpath",
}

var parameterKey = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

// serviceBinding reads the data of an SVCB or HTTPS record. Parameters are
// kept in wire format, which the generic keyNNNNN form states directly.
func (d *fileData) serviceBinding() string {
	priority, target := d.integer(16), d.name()
	d.require(priority != "0" || len(d.tokens) == 0)
	parameters := make(map[uint16][]byte)
	for len(d.tokens) > 0 && !d.failed {
		token := d.take()
		name, value, stated := strings.Cut(token.text, "=")
		if stated && value == "" {
			next := d.take()
			d.require(next.quoted && next.joined)
			value = next.text
		}
		key, generic, ok := readParameterKey(name)
		_, repeated := parameters[key]
		d.require(!token.quoted && ok && !repeated)
		if d.failed {
			return ""
		}
		encoded, ok := encodeParameter(key, value, generic)
		d.require(ok)
		parameters[key] = encoded
	}
	texts := []string{priority, target}
	for _, key := range slices.Sorted(maps.Keys(parameters)) {
		text, ok := describeParameter(key, parameters[key], parameters)
		d.require(ok)
		texts = append(texts, text)
	}
	return d.fields(texts...)
}

// readParameterKey also reports whether the key is a number.
func readParameterKey(name string) (key uint16, generic, ok bool) {
	if !parameterKey.MatchString(name) {
		return 0, false, false
	}
	if digits, numbered := strings.CutPrefix(name, "key"); numbered {
		number, err := strconv.ParseUint(digits, 10, 16)
		return uint16(number), true, err == nil && (digits == "0" || digits[0] != '0')
	}
	for key, known := range parameterNames {
		if known == name {
			return key, false, true
		}
	}
	return 0, false, false
}

func encodeParameter(key uint16, value string, generic bool) ([]byte, bool) {
	if generic {
		return unescape(value)
	}
	var encoded []byte
	switch key {
	case parameterMandatory:
		var keys []uint16
		for _, name := range strings.Split(value, ",") {
			key, _, ok := readParameterKey(name)
			if !ok {
				return nil, false
			}
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			encoded = binary.BigEndian.AppendUint16(encoded, key)
		}
		return encoded, true
	case parameterPort:
		port, err := strconv.ParseUint(value, 10, 16)
		return binary.BigEndian.AppendUint16(nil, uint16(port)), err == nil && isDigits(value)
	case parameterIPv4Hint, parameterIPv6Hint:
		for _, text := range strings.Split(value, ",") {
			address, ok := readAddress(text, key == parameterIPv4Hint)
			if !ok {
				return nil, false
			}
			encoded = append(encoded, address.AsSlice()...)
		}
		return encoded, true
	case parameterECH:
		encoded, err := base64.StdEncoding.DecodeString(value)
		return encoded, err == nil
	case parameterALPN, parameterDocPath:
		raw, ok := unescape(value)
		if !ok || len(raw) == 0 {
			return nil, ok
		}
		return encodeList(raw)
	default:
		return unescape(value)
	}
}

// encodeList splits a list at its commas. A backslash escapes only a comma or
// another backslash.
func encodeList(raw []byte) ([]byte, bool) {
	var encoded, item []byte
	for i := 0; i <= len(raw); i++ {
		if i == len(raw) || raw[i] == ',' {
			if len(item) == 0 || len(item) > 255 {
				return nil, false
			}
			encoded, item = append(append(encoded, byte(len(item))), item...), nil
			continue
		}
		if raw[i] == '\\' {
			if i++; i == len(raw) || raw[i] != ',' && raw[i] != '\\' {
				return nil, false
			}
		}
		item = append(item, raw[i])
	}
	return encoded, true
}

// describeParameter checks a parameter and prints it as dnspython does.
func describeParameter(key uint16, encoded []byte, all map[uint16][]byte) (string, bool) {
	name, known := parameterNames[key]
	if !known {
		name = "key" + strconv.Itoa(int(key))
	}
	var text string
	ok := len(encoded) > 0
	switch key {
	case parameterNoDefaultALPN:
		_, hasProtocols := all[parameterALPN]
		return name, !ok && hasProtocols
	case parameterOHTTP:
		return name, !ok
	case parameterMandatory:
		var names []string
		last := -1
		for ; len(encoded) >= 2; encoded = encoded[2:] {
			required := binary.BigEndian.Uint16(encoded)
			_, present := all[required]
			ok = ok && present && required != parameterMandatory && int(required) > last
			last = int(required)
			requiredName, known := parameterNames[required]
			if !known {
				requiredName = "key" + strconv.Itoa(last)
			}
			names = append(names, requiredName)
		}
		text, ok = strings.Join(names, ","), ok && len(encoded) == 0
	case parameterPort:
		if len(encoded) < 2 {
			return "", false
		}
		text = strconv.Itoa(int(binary.BigEndian.Uint16(encoded)))
	case parameterIPv4Hint, parameterIPv6Hint:
		size := map[uint16]int{parameterIPv4Hint: 4, parameterIPv6Hint: 16}[key]
		var addresses []string
		for ; len(encoded) >= size; encoded = encoded[size:] {
			address, _ := netip.AddrFromSlice(encoded[:size])
			addresses = append(addresses, addressText(address))
		}
		text, ok = strings.Join(addresses, ","), ok && len(encoded) == 0
	case parameterECH:
		// A list of configurations starts with its own length.
		ok = len(encoded) >= 6 && int(binary.BigEndian.Uint16(encoded)) == len(encoded)-2
		text = base64.StdEncoding.EncodeToString(encoded)
	case parameterALPN, parameterDocPath:
		if !ok {
			return name, key == parameterDocPath
		}
		var items []string
		for len(encoded) > 0 {
			end := int(encoded[0]) + 1
			if end == 1 || end > len(encoded) {
				return "", false
			}
			items = append(items, strings.NewReplacer(`\`, `\\`, `,`, `\,`).Replace(string(encoded[1:end])))
			encoded = encoded[end:]
		}
		text = escape([]byte(strings.Join(items, ",")), `"\`, ' ')
	default:
		if !ok {
			return name, true
		}
		text = escape(encoded, `"\`, ' ')
	}
	return name + `="` + text + `"`, ok
}
