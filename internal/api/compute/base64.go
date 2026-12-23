package compute

import (
	"encoding/base64"
	"strings"
)

const base64Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decodeBase64 follows Python's b64decode, which oslo_serialization calls: it
// discards characters outside the alphabet and stops at complete padding.
func decodeBase64(text string) ([]byte, bool) {
	var data strings.Builder
	pads := 0
	for i := range len(text) {
		char := text[i]
		if char == '=' {
			if quad := data.Len() % 4; quad >= 2 {
				if pads++; quad+pads >= 4 {
					break
				}
			}
			continue
		}
		if strings.IndexByte(base64Alphabet, char) >= 0 {
			data.WriteByte(char)
			pads = 0
		}
	}
	encoded := data.String()
	if quad := len(encoded) % 4; quad == 1 || quad > 1 && quad+pads < 4 {
		return nil, false
	}
	decoded, err := base64.RawStdEncoding.DecodeString(encoded)
	return decoded, err == nil
}
