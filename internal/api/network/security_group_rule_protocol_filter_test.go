package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRuleProtocolFilterKeepsQuerySpecificConversions(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{"tcp", "tcp"}, {"TCP", "tcp"}, {"GRE", "gre"},
		{"ipv6-icmp", "ipv6-icmp"}, {"ICMPv6", "icmpv6"},
		{"any", ""}, {"ANY", "any"}, {"Any", "any"},
		{"6", "6"}, {"06", "06"}, {"+6", "+6"}, {" 6 ", " 6 "},
		{"６", "６"}, {"0", "0"}, {"255", "255"},
	} {
		t.Run(test.input, func(t *testing.T) {
			protocol, fault := parseRuleProtocolFilter(test.input)

			require.Nil(t, fault)
			assert.Equal(t, test.want, protocol)
		})
	}
}

func TestRuleProtocolFilterUsesNativeSupportedValuesAndError(t *testing.T) {
	for _, input := range []string{"", "-1", "256", "6.0", "any ", " tcp", "İCMP"} {
		t.Run(input, func(t *testing.T) {
			_, fault := parseRuleProtocolFilter(input)

			require.NotNil(t, fault)
			assert.Equal(t, "SecurityGroupRuleInvalidProtocol", fault.Type)
		})
	}
	_, fault := parseRuleProtocolFilter("bogus")

	require.NotNil(t, fault)
	assert.Equal(t, "Security group rule protocol bogus not supported. Only protocol values "+
		"(None, 'any', 'ah', 'dccp', 'egp', 'esp', 'gre', 'hopopt', 'icmp', 'igmp', 'ip', 'ipip', "+
		"'ipv6-encap', 'ipv6-frag', 'ipv6-icmp', 'icmpv6', 'ipv6-nonxt', 'ipv6-opts', 'ipv6-route', "+
		"'ospf', 'pgm', 'rsvp', 'sctp', 'tcp', 'udp', 'udplite', 'vrrp') "+
		"and integer representations [0 to 255] are supported.", fault.Message)
}
