package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L49-L66
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/shelve.py#L92-L153
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4778-L4799
func TestComputeUnshelveAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "zoned", fixtureImageID)
	action := "/servers/" + serverID + "/action"
	shelve := func() {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.77", http.MethodPost, action, `{"shelve":null}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")
	}
	shelve()

	for _, test := range []struct {
		name    string
		body    string
		message string
	}{
		{"empty object", `{"unshelve":{}}`,
			"Invalid input for field/attribute unshelve. Value: {}. 'availability_zone' is a required property"},
		{"other field", `{"unshelve":{"availability_zone":"nova","host":"sandstack"}}`,
			"Invalid input for field/attribute unshelve. Value: {'availability_zone': 'nova', 'host': 'sandstack'}. " +
				"Additional properties are not allowed ('host' was unexpected)"},
		{"string body", `{"unshelve":"nova"}`,
			"Invalid input for field/attribute unshelve. Value: nova. 'nova' is not of type 'object', 'null'"},
		{"unknown zone", `{"unshelve":{"availability_zone":"elsewhere"}}`,
			"The requested availability zone is not available"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, token, "2.77", http.MethodPost, action, test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}
	for _, body := range []string{`{"unshelve":{"availability_zone":""}}`, `{"unshelve":{"availability_zone":1}}`} {
		status, headers, response := computeVersionCall(t, instance, token, "2.77", http.MethodPost, action, body)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, response)
	}

	zonedStatus, _, zoned := computeVersionCall(t, instance, token, "2.77", http.MethodPost, action,
		`{"unshelve":{"availability_zone":"nova"}}`)
	require.Equal(t, http.StatusAccepted, zonedStatus, "%s", zoned)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	shelve()
	olderStatus, _, older := computeVersionCall(t, instance, token, "2.76", http.MethodPost, action,
		`{"unshelve":{"availability_zone":"elsewhere"}}`)
	require.Equal(t, http.StatusAccepted, olderStatus, "%s", older)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	shelve()
	nullStatus, _, null := computeVersionCall(t, instance, token, "2.77", http.MethodPost, action, `{"unshelve":null}`)
	require.Equal(t, http.StatusAccepted, nullStatus, "%s", null)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	shelve()

	clients.compute.Microversion = "2.77"
	unshelveErr := servers.Unshelve(t.Context(), clients.compute, serverID,
		servers.UnshelveOpts{AvailabilityZone: "nova"}).ExtractErr()

	require.NoError(t, unshelveErr)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	unshelved, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "nova", unshelved.AvailabilityZone)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L93-L111
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4697-L4776
func TestComputeUnshelveToHostWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "hosted", fixtureImageID)
	action := "/servers/" + serverID + "/action"
	status, _, body := computeVersionCall(t, instance, token, "2.91", http.MethodPost, action, `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")

	memberStatus, memberHeaders, member := computeVersionCall(t, instance, token, "2.91", http.MethodPost, action,
		`{"unshelve":{"host":"sandstack"}}`)
	olderStatus, olderHeaders, older := computeVersionCall(t, instance, token, "2.90", http.MethodPost, action,
		`{"unshelve":{"availability_zone":null}}`)

	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"Policy doesn't allow os_compute_api:os-shelve:unshelve_to_host to be performed.",
		memberStatus, memberHeaders, member)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", olderStatus, olderHeaders, older)

	status, _, body = computeVersionCall(t, instance, token, "2.91", http.MethodPost, action,
		`{"unshelve":{"availability_zone":null}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
}
