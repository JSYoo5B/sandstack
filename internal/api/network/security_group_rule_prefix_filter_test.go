package network

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expectations were checked with the pinned netaddr 1.3.0 parser.
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/ip/__init__.py#L879-L932
func TestRemoteIPFilterPreservesHostBitsAndConvertsNumericLengths(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{"192.0.2.7", "192.0.2.7/32"},
		{"192.0.2.7/24", "192.0.2.7/24"},
		{"192.0.2.7/024", "192.0.2.7/24"},
		{"192.0.2.7/+24", "192.0.2.7/24"},
		{"192.0.2.7/2_4", "192.0.2.7/24"},
		{"192.0.2.7/２４", "192.0.2.7/24"},
		{"192.0.2.7/ 24\n", "192.0.2.7/24"},
		{"192.0.2.7/-0", "192.0.2.7/0"},
		{"2001:0DB8:0000::7/64", "2001:db8::7/64"},
		{"2001:db8::7", "2001:db8::7/128"},
		{"::ffff:c000:207/120", "::ffff:192.0.2.7/120"},
	} {
		t.Run(test.input, func(t *testing.T) {
			prefix, fault := parseRemoteIPFilter(test.input)

			require.Nil(t, fault)
			assert.Equal(t, test.want, prefix.String())
		})
	}
	empty, fault := parseRemoteIPFilter("")
	require.Nil(t, fault)
	assert.False(t, empty.IsValid())
}

func TestRemoteIPFilterErrorsRetainOriginalInput(t *testing.T) {
	for _, input := range []string{
		"not-a-prefix", "192.0.2.7/33", "192.0.2.7/-1", "192.0.2.7/",
		"192.0.2.7/24/1", "192.0.2.7/2__4", "192.0.2.7/0x18",
		"192.0.2/24", "192.000.2.7/24", " 192.0.2.7/24", "2001:db8::7/129",
	} {
		t.Run(input, func(t *testing.T) {
			_, fault := parseRemoteIPFilter(input)

			require.NotNil(t, fault)
			assert.Equal(t, "InvalidCIDR", fault.Type)
			assert.Equal(t, fmt.Sprintf("Invalid CIDR %s given as IP prefix.", input), fault.Message)
		})
	}
}
