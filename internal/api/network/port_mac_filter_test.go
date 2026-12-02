package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// These examples follow netaddr's EUI48 parsing and ASCII integer fallback.
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/tests/eui/test_eui.py#L42-L68
func TestNormalizePortMACFilterSupportedEUI48Formats(t *testing.T) {
	const canonical = "00:1b:77:49:54:fd"
	for _, input := range []string{
		canonical, "0:1B:77:49:54:FD", "0-1B-77-49-54-FD",
		"1b:7749:54fd", "001b-7749-54fd", "001b.7749.54fd",
		"01b77-4954fd", "001b77:4954fd", "001b774954fd", "01b774954fd",
		"0:1b:77:49:54:fd\n", "+117965411581", " +117_965_411_581\t",
	} {
		t.Run(input, func(t *testing.T) {
			assert.Equal(t, canonical, normalizePortMACFilter(input))
		})
	}
	for _, test := range []struct {
		input string
		want  string
	}{
		{"10000000000", "01:00:00:00:00:00"},
		{"123456789012", "12:34:56:78:90:12"},
		{"117965411581", "11:79:65:41:15:81"},
		{"123", "00:00:00:00:00:7b"},
		{"281474976710655", "ff:ff:ff:ff:ff:ff"},
		{"FF:FF:FF:FF:FF:FF", "ff:ff:ff:ff:ff:ff"},
		{"0:0:0:0:0:0", "00:00:00:00:00:00"},
		{"-0", "00:00:00:00:00:00"},
	} {
		t.Run(test.input, func(t *testing.T) {
			assert.Equal(t, test.want, normalizePortMACFilter(test.input))
		})
	}
}

func TestNormalizePortMACFilterPreservesInvalidAndUnsupportedInput(t *testing.T) {
	for _, input := range []string{
		"", " ", "not-a-mac", "gg:1b:77:49:54:fd", "0x001b774954fd",
		"00:1b:77:49:54", "001b:7749", "0000000:00000", "0:1b:77:49:54:fd\n\n",
		" 0:1b:77:49:54:fd", "0:1b:77:49:54:fd\r\n", "literal%2F+ mac",
		"-1", "281474976710656", "1__2", "_12", "12_", "+", "1 2",
		// EUI64 and non-ASCII numeric syntax are outside this supported subset.
		"00:00:00:1b:77:49:54:fd", "１１７９６５４１１５８１", "\u00a0117965411581",
	} {
		t.Run(input, func(t *testing.T) {
			assert.Equal(t, input, normalizePortMACFilter(input))
		})
	}
}
