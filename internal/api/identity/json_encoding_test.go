package identity

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These cases follow CPython Lib/json/__init__.py detect_encoding and
// json.loads(bytes), whose decoder uses errors="surrogatepass".
func TestDecodeIdentityJSONBytes(t *testing.T) {
	const document = `{"credentials":{"café":"雪😀"},"second":true}`
	for _, test := range []struct {
		name string
		data []byte
	}{
		{"UTF-8", []byte(document)},
		{"UTF-8 BOM", append([]byte{0xef, 0xbb, 0xbf}, []byte(document)...)},
		{"UTF-16 BE inferred", encodeJSONUnits(document, 2, binary.BigEndian)},
		{"UTF-16 LE inferred", encodeJSONUnits(document, 2, binary.LittleEndian)},
		{"UTF-32 BE inferred", encodeJSONUnits(document, 4, binary.BigEndian)},
		{"UTF-32 LE inferred", encodeJSONUnits(document, 4, binary.LittleEndian)},
		{"UTF-16 BE BOM", append([]byte{0xfe, 0xff}, encodeJSONUnits(document, 2, binary.BigEndian)...)},
		{"UTF-16 LE BOM", append([]byte{0xff, 0xfe}, encodeJSONUnits(document, 2, binary.LittleEndian)...)},
		{"UTF-32 BE BOM", append([]byte{0, 0, 0xfe, 0xff}, encodeJSONUnits(document, 4, binary.BigEndian)...)},
		{"UTF-32 LE BOM", append([]byte{0xff, 0xfe, 0, 0}, encodeJSONUnits(document, 4, binary.LittleEndian)...)},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoded, err := decodeIdentityJSONBytes(test.data)

			require.NoError(t, err)
			assert.Equal(t, document, string(decoded), "transcoding must retain object order")
		})
	}
}

func TestDecodeIdentityJSONBytesShortInputAndBOMPrecedence(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, ""},
		{"one byte", []byte{'0'}, "0"},
		{"two byte BE inference", []byte{0, '0'}, "0"},
		{"two byte LE inference", []byte{'0', 0}, "0"},
		{"three bytes stay UTF-8", []byte{0, '0', 0}, "\x000\x00"},
		{"UTF-32 BOM before UTF-16 BOM", []byte{0xff, 0xfe, 0, 0, '0', 0, 0, 0}, "0"},
		{"UTF-8 BOM only", []byte{0xef, 0xbb, 0xbf}, ""},
		{"strip one BOM", []byte{0xef, 0xbb, 0xbf, 0xef, 0xbb, 0xbf, '0'}, "\ufeff0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoded, err := decodeIdentityJSONBytes(test.data)

			require.NoError(t, err)
			assert.Equal(t, test.want, string(decoded))
		})
	}
}

func TestDecodeIdentityJSONBytesRejectsMalformedEncoding(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
	}{
		{"UTF-8 incomplete", []byte{'"', 0xe2, 0x82}},
		{"UTF-8 continuation", []byte{'"', 0x80, '"'}},
		{"UTF-8 overlong", []byte{'"', 0xc0, 0xaf, '"'}},
		{"UTF-8 out of range", []byte{'"', 0xf4, 0x90, 0x80, 0x80, '"'}},
		{"UTF-16 incomplete", []byte{0xff, 0xfe, '"', 0, 0x80}},
		{"UTF-32 incomplete", []byte{0, 0, 0xfe, 0xff, 0}},
		{"UTF-32 out of range", []byte{0, 0, 0xfe, 0xff, 0, 0x11, 0, 0}},
		{"surrogate invalid escape", []byte{'"', '\\', 0xed, 0xa0, 0x80, '"'}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeIdentityJSONBytes(test.data)

			require.Error(t, err)
		})
	}
}

func TestDecodeIdentityJSONBytesPreservesSurrogatepassForOrderedDecoder(t *testing.T) {
	for _, data := range [][]byte{
		{'"', 0xed, 0xa0, 0x80, '"'},
		{0xfe, 0xff, 0, '"', 0xd8, 0, 0, '"'},
		{0xff, 0xfe, '"', 0, 0, 0xd8, '"', 0},
		{0, 0, 0xfe, 0xff, 0, 0, 0, '"', 0, 0, 0xd8, 0, 0, 0, 0, '"'},
	} {
		decoded, err := decodeIdentityJSONBytes(data)

		require.NoError(t, err)
		assert.Equal(t, `"\ud800"`, string(decoded))
		value, err := decodeOrdered(decoded)
		require.NoError(t, err)
		assert.Equal(t, "\ufffd", value, "retain the existing Go JSON decoder's surrogate behavior")
	}
}

func encodeJSONUnits(text string, width int, order binary.ByteOrder) []byte {
	var encoded []byte
	if width == 2 {
		for _, unit := range utf16.Encode([]rune(text)) {
			var bytes [2]byte
			order.PutUint16(bytes[:], unit)
			encoded = append(encoded, bytes[:]...)
		}
	} else {
		for _, character := range text {
			var bytes [4]byte
			order.PutUint32(bytes[:], uint32(character))
			encoded = append(encoded, bytes[:]...)
		}
	}
	return encoded
}
