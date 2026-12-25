package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L42-L101
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/admin_actions.py#L15-L52
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/admin_actions.py#L23-L46
func TestComputeAdminServerActionsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	act := func(token, body string) (int, http.Header, []byte) {
		t.Helper()
		return computeCall(t, instance, token, http.MethodPost, server+"/action", body)
	}
	show := func() string {
		t.Helper()
		status, _, body := computeCall(t, instance, admin, http.MethodGet, server, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}

	status, headers, body := act(member, `{"os-resetState":{"state":"error"}}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-admin-actions:reset_state", status, headers, body)
	status, headers, body = act(member, `{"injectNetworkInfo":null}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-admin-actions:inject_network_info", status, headers, body)

	for _, test := range []struct{ body, message string }{
		{`{"os-resetState":{"state":"paused"}}`,
			"Invalid input for field/attribute state. Value: paused. 'paused' is not one of ['active', 'error']"},
		{`{"os-resetState":{}}`,
			"Invalid input for field/attribute os-resetState. Value: {}. 'state' is a required property"},
		{`{"os-resetState":null}`,
			"Invalid input for field/attribute os-resetState. Value: None. None is not of type 'object'"},
	} {
		status, headers, body = act(member, test.body)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.Contains(t, string(body), test.message)
	}

	status, headers, body = act(member, `{"resetNetwork":{"any":1}}`)
	require.Equal(t, http.StatusGone, status, "%s", body)
	assert.JSONEq(t, `{"computeFault":{"code":410,
		"message":"This resource is no longer available.  No forwarding address is given."}}`, string(body))

	status, headers, body = act(admin, `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = act(member, `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = act(admin, `{"injectNetworkInfo":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)

	status, _, body = act(admin, `{"os-resetState":{"state":"error"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Contains(t, show(), `"status":"ERROR"`)
	assert.NotContains(t, show(), `"fault"`)

	status, _, body = act(admin, `{"os-resetState":{"state":"active"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Contains(t, show(), `"status":"ACTIVE"`)

	status, _, body = computeCall(t, instance, admin, http.MethodGet, server+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"resetState"`)
	assert.NotContains(t, string(body), "injectNetworkInfo")

	status, headers, body = computeCall(t, instance, admin, http.MethodPost,
		"/servers/00000000-0000-4000-8000-000000000000/action", `{"os-resetState":{"state":"active"}}`)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
}

func TestGophercloudRunsComputeAdminServerActions(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newProjectClients(t, provider).compute
	admin := *provider
	admin.ReauthFunc = nil
	admin.SetToken(issueAdminToken(t, instance, "").ID)
	adminClient := *client
	adminClient.ProviderClient = &admin
	adminClient.Endpoint = instance.URL + computePath + "/"
	adminClient.ResourceBase = ""
	ctx := t.Context()

	require.NoError(t, servers.ResetState(ctx, &adminClient, fixtureServerID, servers.StateError).ExtractErr())
	broken, err := servers.Get(ctx, client, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ERROR", broken.Status)

	require.NoError(t, servers.ResetState(ctx, &adminClient, fixtureServerID, servers.StateActive).ExtractErr())
	require.NoError(t, servers.InjectNetworkInfo(ctx, &adminClient, fixtureServerID).ExtractErr())
	err = servers.ResetNetwork(ctx, &adminClient, fixtureServerID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusGone), "%v", err)
}
