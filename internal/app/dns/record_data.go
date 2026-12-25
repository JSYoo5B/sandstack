package dns

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// errRecordData is a record that does not parse as its type. Designate drops
// the reason and names only the record and the type.
var errRecordData = errors.New("record data does not match the record type")

// recordTypes are the record types Designate supports by default. SOA has no
// parser because clients may not write SOA record sets.
//
// https://github.com/openstack/designate/tree/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects
var recordTypes = map[string]func(string) error{
	"A":     checkIPv4,
	"AAAA":  checkIPv6,
	"CAA":   checkCAA,
	"CERT":  checkCERT,
	"CNAME": checkTarget,
	"HTTPS": checkHTTPS,
	"MX":    checkMX,
	"NAPTR": checkNAPTR,
	"NS":    checkTarget,
	"PTR":   checkTarget,
	"SOA":   func(string) error { return nil },
	"SPF":   checkSPF,
	"SRV":   checkSRV,
	"SSHFP": checkSSHFP,
	"SVCB":  checkSVCB,
	"TLSA":  checkTLSA,
	"TXT":   checkTXT,
}

var (
	sshFingerprint = regexp.MustCompile(`^([0-9A-Fa-f]{10,40}|[0-9A-Fa-f]{64})$`)
	naptrFlags     = regexp.MustCompile(`^[APSUapsu]*$`)
	naptrService   = regexp.MustCompile(`^([A-Za-z]([A-Za-z0-9]*)(\+[A-Za-z]([A-Za-z0-9]{0,31}))*)?$`)
	caaParameter   = regexp.MustCompile(`^\s[A-Za-z0-9]+=[A-Za-z0-9]+`)
	mailURL        = regexp.MustCompile(`^mailto:[A-Za-z0-9_\-]+(\+[A-Za-z0-9_\-]+)?@`)
	webURL         = regexp.MustCompile(`^https?://[^\n]*/`)
	hexText        = regexp.MustCompile(`^[0-9A-Fa-f]*$`)
	certificate    = regexp.MustCompile(`^[^\n]*$`)
)

func refuseUnless(valid bool) error {
	if !valid {
		return errRecordData
	}
	return nil
}

func checkIPv4(data string) error {
	address, err := netip.ParseAddr(data)
	return refuseUnless(err == nil && address.Is4())
}

func checkIPv6(data string) error {
	address, err := netip.ParseAddr(data)
	return refuseUnless(err == nil && address.Is6() && address.Zone() == "")
}

func checkTarget(data string) error {
	return refuseUnless(checkDomain(data) == nil)
}

func checkMX(data string) error {
	fields := strings.Split(data, " ")
	return refuseUnless(len(fields) == 2 && isPlainInteger(fields[0], 65535) &&
		strings.HasSuffix(fields[1], ".") && len([]rune(fields[1])) <= 255)
}

func checkSRV(data string) error {
	fields := strings.Split(data, " ")
	return refuseUnless(len(fields) == 4 && isInteger(fields[0], 65535) && isInteger(fields[1], 65535) &&
		isInteger(fields[2], 65535) && checkDomain(fields[3]) == nil)
}

func checkSSHFP(data string) error {
	fields := strings.Split(data, " ")
	return refuseUnless(len(fields) == 3 && isPlainInteger(fields[0], 4) && isPlainInteger(fields[1], 2) &&
		sshFingerprint.MatchString(fields[2]))
}

func checkNAPTR(data string) error {
	fields := strings.Split(data, " ")
	if len(fields) != 6 || !isInteger(fields[0], 65535) || !isInteger(fields[1], 65535) {
		return errRecordData
	}
	flags, service, expression := unquote(fields[2]), unquote(fields[3]), unquote(fields[4])
	for _, field := range []string{flags, service, expression} {
		if len([]rune(field)) > 255 {
			return errRecordData
		}
	}
	return refuseUnless(naptrFlags.MatchString(flags) && naptrService.MatchString(service) &&
		isSubstitution(expression) && checkDomain(fields[5]) == nil)
}

func unquote(field string) string {
	if strings.HasPrefix(field, `"`) && strings.HasSuffix(field, `"`) {
		if len(field) < 2 {
			return ""
		}
		return field[1 : len(field)-1]
	}
	return field
}

// isSubstitution matches RE_NAPTR_REGEXP: an expression and a replacement
// between three equal delimiters, optionally followed by i.
func isSubstitution(expression string) bool {
	if expression == "" {
		return true
	}
	characters := []rune(expression)
	delimiter := characters[0]
	if delimiter >= '0' && delimiter <= '9' || delimiter == 'i' || delimiter == '\\' {
		return false
	}
	characters = characters[1:]
	if len(characters) > 0 && characters[len(characters)-1] == 'i' {
		characters = characters[:len(characters)-1]
	}
	if len(characters) == 0 || characters[len(characters)-1] != delimiter {
		return false
	}
	return slices.Contains(characters[:len(characters)-1], delimiter)
}

// checkCAA indexes past a property without a value, which Designate reports
// as the IndexError it raises.
func checkCAA(data string) error {
	flags, property, ok := strings.Cut(data, " ")
	if !ok || !isInteger(flags, 255) {
		return errRecordData
	}
	tag, value, ok := strings.Cut(property, " ")
	if !ok {
		return &typeError{name: "IndexError", message: "list index out of range"}
	}
	switch tag {
	case "issue", "issuewild":
		parts := strings.Split(value, ";")
		if !isDomain(parts[0] + ".") {
			return errRecordData
		}
		for _, parameter := range parts[1:] {
			if !caaParameter.MatchString(parameter) {
				return errRecordData
			}
		}
		return nil
	case "iodef":
		if mailURL.MatchString(value) {
			return refuseUnless(isDomain(strings.Split(value, "@")[1] + "."))
		}
		return refuseUnless(webURL.MatchString(value) && isDomain(strings.Split(value, "/")[2]+"."))
	default:
		return errRecordData
	}
}

var certificateTypes = []string{
	"PKIX", "SPKI", "PGP", "IPKIX", "ISPKI", "IPGP", "ACPKIX", "IACPKIX", "URI", "OID", "DPKIX", "DPTR",
}

var certificateAlgorithms = []string{
	"RSAMD5", "DSA", "RSASHA1", "DSA-NSEC3-SHA1", "RSASHA1-NSEC3-SHA1", "RSASHA256", "RSASHA512",
	"ECC-GOST", "ECDSAP256SHA256", "ECDSAP384SHA384", "ED25519", "ED448",
}

func checkCERT(data string) error {
	fields := strings.SplitN(data, " ", 4)
	return refuseUnless(len(fields) == 4 &&
		(slices.Contains(certificateTypes, fields[0]) || isDigits(fields[0]) && isInteger(fields[0], 65535)) &&
		isInteger(fields[1], 65535) &&
		(slices.Contains(certificateAlgorithms, fields[2]) || isDigits(fields[2]) && isInteger(fields[2], 255)) &&
		certificate.MatchString(fields[3]) && isBase64(asciiOnly(strings.ReplaceAll(fields[3], " ", ""))))
}

// isBase64 accepts what Python's lenient b64decode does: characters outside
// the alphabet are ignored, and what remains must be padded.
func isBase64(text string) bool {
	characters, padding := 0, 0
	for _, r := range text {
		switch {
		case r == '=':
			padding++
			if characters%4 >= 2 && characters%4+padding >= 4 {
				return true
			}
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '+', r == '/':
			characters++
			padding = 0
		case r > 127:
			return false
		}
	}
	return characters%4 == 0
}

func checkTLSA(data string) error {
	fields := strings.FieldsFunc(strings.NewReplacer("(", "", ")", "").Replace(data), pythontext.IsSpace)
	if len(fields) < 4 {
		return errRecordData
	}
	association := strings.Join(fields[3:], "")
	valid := len(association)%2 == 0 && len(association) <= 65535 && hexText.MatchString(association)
	for _, field := range fields[:3] {
		valid = valid && isInteger(field, 255)
	}
	if !valid {
		return errRecordData
	}
	switch matching, _ := pythonInt(fields[2]); matching {
	case 1:
		return refuseUnless(len(association) == 64)
	case 2:
		return refuseUnless(len(association) == 128)
	}
	return nil
}

func checkTXT(data string) error {
	if strings.HasSuffix(data, `\`) {
		return errRecordData
	}
	if len([]rune(data)) <= 255 {
		return checkTextString(data)
	}
	stripped := strings.Trim(data, `"`)
	quoted := strings.HasPrefix(data, `"`) && strings.HasSuffix(data, `"`)
	if !quoted && !strings.Contains(stripped, `" "`) {
		return errRecordData
	}
	for _, text := range strings.Split(stripped, `" "`) {
		if err := checkTextString(`"` + text + `"`); err != nil {
			return err
		}
	}
	return nil
}

func checkTextString(text string) error {
	opened, closed := strings.HasPrefix(text, `"`), strings.HasSuffix(text, `"`)
	if len([]rune(text)) > 255 || opened != closed {
		return errRecordData
	}
	return checkQuoting(text, opened)
}

func checkSPF(data string) error {
	return checkQuoting(data, strings.HasPrefix(data, `"`) || strings.HasSuffix(data, `"`))
}

func checkQuoting(text string, quoted bool) error {
	if strings.Contains(text, "\n") {
		return errRecordData
	}
	if !quoted {
		return refuseUnless(strings.IndexFunc(text, pythontext.IsSpace) < 0)
	}
	inner := strings.Trim(text, `"`)
	for i := range inner {
		if inner[i] == '"' && inner[i-1] != '\\' {
			return errRecordData
		}
	}
	return nil
}

func isInteger(text string, maximum int64) bool {
	number, err := pythonInt(text)
	return err == nil && number >= 0 && number <= maximum
}

// isPlainInteger also refuses signs, padding, and leading zeros.
func isPlainInteger(text string, maximum int64) bool {
	number, err := pythonInt(text)
	return err == nil && number >= 0 && number <= maximum && strconv.FormatInt(number, 10) == text
}

func isNumeric(text string) bool {
	return text != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsNumber(r) }) < 0
}

func asciiOnly(text string) string {
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			return -1
		}
		return r
	}, text)
}

func isDigits(text string) bool {
	return text != "" && strings.Trim(text, "0123456789") == ""
}
