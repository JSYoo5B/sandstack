package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L24-L49
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/validators/__init__.py#L742-L790
func TestPortExtraDHCPOptionsValidationWire(t *testing.T) {
	f := newExtraDHCPWireFixture(t)
	nameTooLong := strings.Repeat("界", 65)
	valueTooLong := strings.Repeat("値", 256)
	tests := []struct {
		name    string
		options string
		reason  string
	}{
		{"outer scalar", `"bad"`, "'bad' is not a list"},
		{"missing name", `[{"opt_value":"pxe.efi"}]`,
			"No valid key specs matched for: {'opt_value': 'pxe.efi'}"},
		{"missing value", `[{"opt_name":"bootfile-name"}]`,
			"No valid key specs matched for: {'opt_name': 'bootfile-name'}"},
		{"unknown field", `[{"opt_name":"bootfile-name","opt_value":"pxe.efi","extra":1}]`,
			"No valid key specs matched for: {'opt_name': 'bootfile-name', 'opt_value': 'pxe.efi', 'extra': 1}"},
		{"invalid version conversion", `[{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":"bad"}]`,
			"'bad' is not an integer"},
		{"boolean version enum", `[{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":true}]`,
			"No valid key specs matched for: {'opt_name': 'bootfile-name', 'opt_value': 'pxe.efi', 'ip_version': 1}"},
		{"converted version enum", `[{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":5.9}]`,
			"No valid key specs matched for: {'opt_name': 'bootfile-name', 'opt_value': 'pxe.efi', 'ip_version': 5}"},
		{"ordinary blank", `[{"opt_name":"bootfile-name","opt_value":" "}]`,
			"No valid key specs matched for: {'opt_name': 'bootfile-name', 'opt_value': ' '}"},
		{"ordinary multiline", `[{"opt_name":"bootfile-name","opt_value":"a\nb"}]`,
			`No valid key specs matched for: {'opt_name': 'bootfile-name', 'opt_value': 'a\nb'}`},
		{"special name is case sensitive", `[{"opt_name":"Router","opt_value":""}]`,
			"No valid key specs matched for: {'opt_name': 'Router', 'opt_value': ''}"},
		{"name codepoint limit", fmt.Sprintf(`[{"opt_name":%q,"opt_value":"value"}]`, nameTooLong),
			fmt.Sprintf("No valid key specs matched for: {'opt_name': '%s', 'opt_value': 'value'}", nameTooLong)},
		{"value codepoint limit", fmt.Sprintf(`[{"opt_name":"custom","opt_value":%q}]`, valueTooLong),
			fmt.Sprintf("No valid key specs matched for: {'opt_name': 'custom', 'opt_value': '%s'}", valueTooLong)},
		{"duplicate before conversion", `[{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":"bad"},` +
			`{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":"bad"}]`,
			"Duplicate items in the list: '{'opt_name': 'bootfile-name', 'opt_value': 'pxe.efi', 'ip_version': 'bad'}'"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, method := range []string{http.MethodPost, http.MethodPut} {
				path := f.portPath
				payload := f.payload(test.options)
				if method == http.MethodPost {
					path = portsPath
					payload = f.createPayload(test.options)
				}
				status, headers, body := request(t, f.instance, method, path,
					payload, f.auth)

				require.Equal(t, http.StatusBadRequest, status, "%s: %s", method, body)
				assertExtraDHCPWireError(t, headers, body, "InvalidInput",
					"Invalid input for operation: "+test.reason+".")
				assert.JSONEq(t, string(f.original), string(f.read(t)))
				assert.JSONEq(t, string(f.originalList), string(f.list(t)))
			}
		})
	}

	// Python JSON decodes this exponent as infinity; int(inf) raises OverflowError.
	// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L514-L521
	status, headers, body := request(t, f.instance, http.MethodPut, f.portPath,
		f.payload(`[{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":1e1000}]`), f.auth)

	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assertExtraDHCPWireError(t, headers, body, "HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
	assert.JSONEq(t, string(f.original), string(f.read(t)))
}

// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/db/extradhcpopt_db.py#L72-L114
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/services/revisions/revision_plugin.py#L164-L189
func TestPortExtraDHCPOptionsNoopsAndRevisionWire(t *testing.T) {
	f := newExtraDHCPWireFixture(t)
	for _, options := range []string{
		`null`, `[]`,
		`[{"opt_name":"bootfile-name","opt_value":"pxe.efi"}]`,
		`[{"opt_name":"absent","opt_value":null}]`,
	} {
		status, headers, body := request(t, f.instance, http.MethodPut, f.portPath, f.payload(options), f.auth)

		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, string(f.original), string(body))
		assert.JSONEq(t, string(f.original), string(f.read(t)))
	}
	var before, after struct {
		Port map[string]json.RawMessage `json:"port"`
	}
	require.NoError(t, json.Unmarshal(f.original, &before))
	status, headers, body := request(t, f.instance, http.MethodPut, f.portPath,
		f.payload(`[{"opt_name":"bootfile-name","opt_value":"changed.efi"},`+
			`{"opt_name":"bootfile-name","opt_value":"pxe.efi"}]`), f.auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	require.NoError(t, json.Unmarshal(body, &after))
	var oldRevision, newRevision int
	require.NoError(t, json.Unmarshal(before.Port["revision_number"], &oldRevision))
	require.NoError(t, json.Unmarshal(after.Port["revision_number"], &newRevision))
	assert.Equal(t, oldRevision+1, newRevision, "intermediate option writes revise the port even when the final value is unchanged")
	delete(before.Port, "revision_number")
	delete(before.Port, "updated_at")
	delete(after.Port, "revision_number")
	delete(after.Port, "updated_at")
	assert.Equal(t, before.Port, after.Port)
	assert.JSONEq(t, string(body), string(f.read(t)))
}

// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L24-L49
func TestPortExtraDHCPOptionsBlankValuesAndCodepointLimitsWire(t *testing.T) {
	f := newExtraDHCPWireFixture(t)
	longName, longValue := strings.Repeat("界", 64), strings.Repeat("値", 255)
	options := fmt.Sprintf(`[{"opt_name":"router","opt_value":""},`+
		`{"opt_name":"classless-static-route","opt_value":"a\nb","ip_version":"６"},`+
		`{"opt_name":%q,"opt_value":%q,"ip_version":"４"},`+
		`{"opt_name":"bootfile-name","opt_value":"pxe.efi","ip_version":4.9}]`, longName, longValue)
	status, headers, body := request(t, f.instance, http.MethodPut, f.portPath, f.payload(options), f.auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var result struct {
		Port struct {
			Options  []extraDHCPWireOption `json:"extra_dhcp_opts"`
			FixedIPs json.RawMessage       `json:"fixed_ips"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	assert.ElementsMatch(t, []extraDHCPWireOption{
		{"bootfile-name", "pxe.efi", 4},
		{"router", "", 4},
		{"classless-static-route", "a\nb", 6},
		{longName, longValue, 4},
	}, result.Port.Options)
	assert.JSONEq(t, `[{"subnet_id":"`+f.subnetID+`","ip_address":"10.66.0.2"}]`, string(result.Port.FixedIPs))
	assert.JSONEq(t, string(body), string(f.read(t)))
}

func TestPortExtraDHCPOptionsConvertedDuplicateRollsBackWire(t *testing.T) {
	f := newExtraDHCPWireFixture(t)
	status, headers, body := request(t, f.instance, http.MethodPost, portsPath,
		f.createPayload(`[{"opt_name":"bootfile-name","opt_value":"first","ip_version":4},`+
			`{"opt_name":"bootfile-name","opt_value":"second","ip_version":"4"}]`), f.auth)

	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	var failure struct {
		Error struct {
			Type, Message, Detail string
		} `json:"NeutronError"`
	}
	require.NoError(t, json.Unmarshal(body, &failure))
	assert.Equal(t, "NeutronDbObjectDuplicateEntry", failure.Error.Type)
	assert.Empty(t, failure.Error.Detail)
	assert.NotEmpty(t, failure.Error.Message, "database diagnostics vary by native backend")
	assert.JSONEq(t, string(f.original), string(f.read(t)))
	assert.JSONEq(t, string(f.originalList), string(f.list(t)))
}

type extraDHCPWireOption struct {
	Name      string `json:"opt_name"`
	Value     string `json:"opt_value"`
	IPVersion int    `json:"ip_version"`
}

type extraDHCPWireFixture struct {
	instance     *httptest.Server
	auth         map[string]string
	networkID    string
	subnetID     string
	portPath     string
	original     []byte
	originalList []byte
}

func newExtraDHCPWireFixture(t *testing.T) extraDHCPWireFixture {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	f := extraDHCPWireFixture{
		instance: instance, auth: map[string]string{"X-Auth-Token": provider.Token()},
		networkID: resources.networkID, subnetID: resources.subnetID,
	}
	status, headers, body := request(t, instance, http.MethodPost, portsPath,
		f.createPayload(`[{"opt_name":"bootfile-name","opt_value":"pxe.efi"}]`), f.auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var created struct {
		Port struct{ ID string } `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotEmpty(t, created.Port.ID)
	f.portPath = portsPath + "/" + created.Port.ID
	f.original = f.read(t)
	f.originalList = f.list(t)
	return f
}

func (f extraDHCPWireFixture) payload(options string) string {
	return fmt.Sprintf(`{"port":{"extra_dhcp_opts":%s}}`, options)
}

func (f extraDHCPWireFixture) createPayload(options string) string {
	return fmt.Sprintf(`{"port":{"network_id":%q,"extra_dhcp_opts":%s}}`, f.networkID, options)
}

func (f extraDHCPWireFixture) read(t *testing.T) []byte {
	t.Helper()
	status, headers, body := request(t, f.instance, http.MethodGet, f.portPath, "", f.auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	return body
}

func (f extraDHCPWireFixture) list(t *testing.T) []byte {
	t.Helper()
	status, headers, body := request(t, f.instance, http.MethodGet, portsPath+"?network_id="+f.networkID, "", f.auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	return body
}

func assertExtraDHCPWireError(t *testing.T, headers http.Header, body []byte, kind, message string) {
	t.Helper()
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	want, err := json.Marshal(map[string]any{
		"NeutronError": map[string]string{"type": kind, "message": message, "detail": ""},
	})
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(body))
}
