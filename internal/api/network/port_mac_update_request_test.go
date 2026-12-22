package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseUpdatePortMACPreservesOptionalAndOtherChanges(t *testing.T) {
	for _, test := range []struct {
		name, body string
		mac        *string
	}{
		{"omitted", `{"port":{"name":"renamed","description":"PXE"}}`, nil},
		{"null regeneration", `{"port":{"name":"renamed","description":"PXE","mac_address":null}}`, macUpdateString("")},
		{"canonical conversion", `{"port":{"name":"renamed","description":"PXE","mac_address":"FA-16-3E-00-00-AA"}}`, macUpdateString("fa:16:3e:00:00:aa")},
		{"integer conversion", `{"port":{"name":"renamed","description":"PXE","mac_address":1}}`, macUpdateString("00:00:00:00:00:01")},
	} {
		t.Run(test.name, func(t *testing.T) {
			params, err := parseUpdatePort([]byte(test.body))

			require.NoError(t, err)
			assert.Equal(t, test.mac, params.changes.MACAddress)
			require.NotNil(t, params.changes.Name)
			assert.Equal(t, "renamed", *params.changes.Name)
			require.NotNil(t, params.changes.Description)
			assert.Equal(t, "PXE", *params.changes.Description)
			if test.mac == nil {
				assert.Empty(t, params.macPolicyRule)
			} else {
				assert.Contains(t, params.macPolicyRule, "update_port:mac_address")
			}
		})
	}
}

func TestParseUpdatePortMACRetainsTypedFailures(t *testing.T) {
	params, err := parseUpdatePort([]byte(`{"port":{"mac_address":"bad"}}`))
	var invalid portMACRequestError
	require.ErrorAs(t, err, &invalid)
	assert.EqualError(t, err, "Invalid input for mac_address. Reason: 'bad' is not a valid MAC address.")
	assert.Empty(t, params.macPolicyRule)

	params, err = parseUpdatePort([]byte(`{"port":{"mac_address":1.0}}`))
	var conversion portMACConversionError
	assert.ErrorAs(t, err, &conversion)
	assert.Empty(t, params.macPolicyRule)

	_, err = parseUpdatePort([]byte(`{"port":{"mac_address":1,"unsupported":true}}`))
	assert.EqualError(t, err, "Unrecognized attribute(s) 'unsupported'")
}

func macUpdateString(value string) *string { return &value }
