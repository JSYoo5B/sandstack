package keymanager

import (
	"encoding/base64"
	"slices"
	"strings"
)

const (
	plainText   = "text/plain"
	octetStream = "application/octet-stream"
	pkcs8       = "application/pkcs8"

	maxPayloadBytes = 20000
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/util/mime_types.py#L22-L105
var (
	plainTextTypes  = []string{plainText, "text/plain;charset=utf-8", "text/plain; charset=utf-8"}
	binaryTypes     = []string{octetStream, pkcs8}
	supportedTypes  = slices.Concat(plainTextTypes, binaryTypes)
	binaryEncodings = []string{"base64", "binary"}
)

// normalizeContentType returns the stored form of a payload content type, or
// the value itself when Barbican does not know it.
func normalizeContentType(value string) string {
	parts := strings.Split(value, ";")
	base := strings.ToLower(strings.TrimSpace(parts[0]))
	if len(parts) > 1 {
		_, charset, found := strings.Cut(parts[1], "=")
		if !found || !strings.EqualFold(strings.TrimSpace(charset), "utf-8") {
			return value
		}
	}
	if base == plainText || slices.Contains(binaryTypes, base) {
		return base
	}
	return value
}

func isSupportedContentType(value string) bool {
	return slices.Contains(supportedTypes, normalizeContentType(value))
}

// decodeBase64Body decodes the bytes of a request body. Python skips bytes
// outside ASCII as well there, while it refuses such characters in text.
//
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/store_crypto.py#L92-L93
func decodeBase64Body(body []byte) ([]byte, bool) {
	ascii := slices.DeleteFunc(slices.Clone(body), func(b byte) bool { return b >= 0x80 })
	return decodeBase64(string(ascii))
}

// decodeBase64 follows Python's b64decode, which skips characters outside the
// alphabet and stops at the padding that completes a group.
func decodeBase64(value string) ([]byte, bool) {
	var digits []byte
	pads := 0
	for i := 0; i < len(value); i++ {
		character := value[i]
		switch {
		case character >= 0x80:
			return nil, false
		case character == '=':
			pads++
			if position := len(digits) % 4; position >= 2 && position+pads >= 4 {
				decoded, err := base64.RawStdEncoding.DecodeString(string(digits))
				return decoded, err == nil
			}
		case isBase64Digit(character):
			digits, pads = append(digits, character), 0
		}
	}
	if len(digits)%4 != 0 {
		return nil, false
	}
	decoded, err := base64.RawStdEncoding.DecodeString(string(digits))
	return decoded, err == nil
}

func isBase64Digit(character byte) bool {
	return character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' ||
		character >= '0' && character <= '9' || character == '+' || character == '/'
}
