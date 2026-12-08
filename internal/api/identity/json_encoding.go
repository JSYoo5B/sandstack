package identity

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

// decodeIdentityJSONBytes follows Python json.loads(bytes): BOM detection takes
// precedence over the zero-byte UTF-16/32 heuristic, with UTF-8 as the default.
// Decoding is strict except for Python's surrogatepass behavior. Raw surrogate
// code points are emitted as JSON escapes for the existing ordered decoder.
// JSON syntax and object ordering remain the responsibility of that decoder.
func decodeIdentityJSONBytes(data []byte) ([]byte, error) {
	width := 1
	var order binary.ByteOrder = binary.BigEndian
	switch {
	case bytes.HasPrefix(data, []byte{0, 0, 0xfe, 0xff}):
		width, data = 4, data[4:]
	case bytes.HasPrefix(data, []byte{0xff, 0xfe, 0, 0}):
		width, order, data = 4, binary.LittleEndian, data[4:]
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		width, data = 2, data[2:]
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		width, order, data = 2, binary.LittleEndian, data[2:]
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		data = data[3:]
	case len(data) >= 4 && data[0] == 0:
		width = 4
		if data[1] != 0 {
			width = 2
		}
	case len(data) >= 4 && data[1] == 0:
		width, order = 4, binary.LittleEndian
		if data[2] != 0 || data[3] != 0 {
			width = 2
		}
	case len(data) == 2 && data[0] == 0:
		width = 2
	case len(data) == 2 && data[1] == 0:
		width, order = 2, binary.LittleEndian
	}
	if len(data)%width != 0 {
		return nil, errors.New("truncated JSON byte encoding")
	}

	decoded := make([]byte, 0, len(data))
	inString, escaped := false, false
	for len(data) > 0 {
		var character rune
		switch width {
		case 1:
			var size int
			character, size = utf8.DecodeRune(data)
			if character == utf8.RuneError && size == 1 {
				// utf8.DecodeRune rejects surrogates; Python's surrogatepass
				// accepts their otherwise well-formed three-byte encoding.
				if len(data) < 3 || data[0] != 0xed || data[1] < 0xa0 ||
					data[1] > 0xbf || data[2] < 0x80 || data[2] > 0xbf {
					return nil, errors.New("invalid UTF-8 JSON bytes")
				}
				character = rune(data[0]&0x0f)<<12 | rune(data[1]&0x3f)<<6 | rune(data[2]&0x3f)
				size = 3
			}
			data = data[size:]
		case 2:
			character = rune(order.Uint16(data))
			data = data[2:]
			if character >= 0xd800 && character <= 0xdbff && len(data) >= 2 {
				low := rune(order.Uint16(data))
				if low >= 0xdc00 && low <= 0xdfff {
					character = utf16.DecodeRune(character, low)
					data = data[2:]
				}
			}
		case 4:
			value := order.Uint32(data)
			if value > utf8.MaxRune {
				return nil, errors.New("invalid UTF-32 JSON code point")
			}
			character = rune(value)
			data = data[4:]
		}

		if character >= 0xd800 && character <= 0xdfff {
			if inString && escaped {
				// A raw surrogate after a backslash is an invalid JSON escape.
				// Escaping it again would accidentally turn invalid input valid.
				return nil, errors.New("invalid JSON escape before surrogate")
			}
			decoded = fmt.Appendf(decoded, `\u%04x`, character)
			continue
		}
		decoded = utf8.AppendRune(decoded, character)
		if inString {
			if escaped {
				escaped = false
			} else if character == '\\' {
				escaped = true
			} else if character == '"' {
				inString = false
			}
		} else if character == '"' {
			inString = true
		}
	}
	return decoded, nil
}
