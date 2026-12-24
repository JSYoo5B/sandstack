package dns

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// The names dnspython has for the numbers in a CERT record.
//
// https://github.com/rthalley/dnspython/blob/v2.9.2/dns/rdtypes/ANY/CERT.py
// https://github.com/rthalley/dnspython/blob/v2.9.2/dns/dnssectypes.py
var (
	certificateTypeNames = map[int64]string{
		1: "PKIX", 2: "SPKI", 3: "PGP", 4: "IPKIX", 5: "ISPKI", 6: "IPGP", 7: "ACPKIX", 8: "IACPKIX",
		253: "URI", 254: "OID",
	}
	keyAlgorithmNames = map[int64]string{
		1: "RSAMD5", 2: "DH", 3: "DSA", 4: "ECC", 5: "RSASHA1", 6: "DSANSEC3SHA1", 7: "RSASHA1NSEC3SHA1",
		8: "RSASHA256", 10: "RSASHA512", 12: "ECCGOST", 13: "ECDSAP256SHA256", 14: "ECDSAP384SHA384",
		15: "ED25519", 16: "ED448", 18: "MLDSA44", 252: "INDIRECT", 253: "PRIVATEDNS", 254: "PRIVATEOID",
	}
)

// certificate reads the data of a CERT record.
func (d *fileData) certificate() string {
	kind := string(d.bytes())
	if digits, ok := integers.Parse(kind); ok {
		number, err := strconv.ParseUint(digits, 10, 16)
		d.require(err == nil)
		kind = numberName(certificateTypeNames, int64(number))
	} else {
		d.require(hasName(certificateTypeNames, kind))
	}
	tag := d.integer(16)
	algorithm := strings.ToUpper(string(d.bytes()))
	if isDigits(algorithm) {
		number, err := strconv.ParseUint(algorithm, 10, 8)
		d.require(err == nil)
		algorithm = numberName(keyAlgorithmNames, int64(number))
	} else {
		d.require(hasName(keyAlgorithmNames, algorithm))
	}
	var encoded strings.Builder
	d.require(len(d.tokens) > 0)
	for len(d.tokens) > 0 {
		encoded.WriteString(d.word())
	}
	raw, err := base64.StdEncoding.DecodeString(encoded.String())
	d.require(err == nil)
	fields := []string{kind, tag, algorithm}
	for chunk := range slices.Chunk([]byte(base64.StdEncoding.EncodeToString(raw)), 32) {
		fields = append(fields, string(chunk))
	}
	return d.fields(fields...)
}

func numberName(names map[int64]string, number int64) string {
	if name, ok := names[number]; ok {
		return name
	}
	return strconv.FormatInt(number, 10)
}

func hasName(names map[int64]string, wanted string) bool {
	for _, name := range names {
		if name == wanted {
			return true
		}
	}
	return false
}
