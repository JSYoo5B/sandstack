package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRulePortFilterConvertsIntegersWithinInclusiveBounds(t *testing.T) {
	for _, test := range []struct {
		input string
		want  int
	}{
		{"0", 0}, {"-0", 0}, {"65535", 65535}, {"+00022", 22},
		{" 4_4_3\t", 443}, {"４４３", 443}, {"٨", 8},
	} {
		t.Run(test.input, func(t *testing.T) {
			port, fault := parseRulePortFilter(test.input)

			require.Nil(t, fault)
			assert.Equal(t, test.want, port)
		})
	}
}

func TestRulePortFilterPreservesNativeErrors(t *testing.T) {
	for _, test := range []struct {
		input   string
		message string
	}{
		{"", "Invalid value for port "},
		{"-1", "Invalid value for port -1"},
		{"65536", "Invalid value for port 65536"},
		{"4.0", "Invalid value for port 4.0"},
		{" 22x ", "Invalid value for port  22x "},
		{"999999999999999999999999", "Invalid value for port 999999999999999999999999"},
	} {
		t.Run(test.input, func(t *testing.T) {
			_, fault := parseRulePortFilter(test.input)

			require.NotNil(t, fault)
			assert.Equal(t, "SecurityGroupInvalidPortValue", fault.Type)
			assert.Equal(t, test.message, fault.Message)
		})
	}
}
