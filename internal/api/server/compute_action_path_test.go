package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudReadsActionsWithEscapedServerAndRequestIDs(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	pages, err := instanceactions.List(clients.compute, fixtureServerID, nil).AllPages(ctx)
	require.NoError(t, err)
	baseline, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)
	require.Len(t, baseline, 1)
	assert.Equal(t, "create", baseline[0].Action)
	expected, err := instanceactions.Get(ctx, clients.compute, fixtureServerID, baseline[0].RequestID).Extract()
	require.NoError(t, err)
	escapedServer := "%64" + fixtureServerID[1:]
	escapedRequest := "%72" + baseline[0].RequestID[1:]
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+fixtureServerID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	pages, err = instanceactions.List(clients.compute, escapedServer, nil).AllPages(ctx)

	require.NoError(t, err)
	listed, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, listed)
	shown, err := instanceactions.Get(ctx, clients.compute, escapedServer, escapedRequest).Extract()
	require.NoError(t, err)
	assert.Equal(t, expected, shown)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/instance_actions.py#L89-L96
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/instance_actions.py#L149-L159
func TestNovaActionRoutesDecodeServerAndRequestIDsOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	canonicalPath := computePath + "/servers/" + fixtureServerID + "/os-instance-actions"
	status, _, canonicalList := request(t, instance, http.MethodGet, canonicalPath, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", canonicalList)
	var response struct {
		Actions []struct {
			RequestID string `json:"request_id"`
			ServerID  string `json:"instance_uuid"`
			ProjectID string `json:"project_id"`
			Action    string `json:"action"`
		} `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(canonicalList, &response))
	require.Len(t, response.Actions, 1)
	creation := response.Actions[0]
	assert.Equal(t, fixtureServerID, creation.ServerID)
	assert.Equal(t, tokenProjectID(t, provider), creation.ProjectID)
	assert.Equal(t, "create", creation.Action)
	require.Regexp(t, novaRequestIDPattern, creation.RequestID)
	status, _, canonicalDetail := request(t, instance, http.MethodGet, canonicalPath+"/"+creation.RequestID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", canonicalDetail)
	escapedServer := "%64" + fixtureServerID[1:]
	escapedRequest := "%72" + creation.RequestID[1:]
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, provider)} {
		t.Run(prefix+" list", func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet,
				prefix+"/servers/"+escapedServer+"/os-instance-actions", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, string(canonicalList), string(body))
		})
		for _, ids := range []struct{ name, server, request string }{
			{"server only", escapedServer, creation.RequestID},
			{"request only", fixtureServerID, escapedRequest},
			{"both", escapedServer, escapedRequest},
		} {
			t.Run(prefix+" "+ids.name, func(t *testing.T) {
				status, headers, body := request(t, instance, http.MethodGet,
					prefix+"/servers/"+ids.server+"/os-instance-actions/"+ids.request, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, string(canonicalDetail), string(body))
			})
		}
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, suffix := range []string{"", "/" + escapedRequest} {
		path := computePath + "/servers/" + escapedServer + "/os-instance-actions" + suffix
		for _, denied := range []struct {
			token, kind string
			status      int
		}{
			{"", "unauthorized", http.StatusUnauthorized},
			{"invalid-token", "unauthorized", http.StatusUnauthorized},
			{second.Token(), "itemNotFound", http.StatusNotFound},
			{unscoped.Token(), "forbidden", http.StatusForbidden},
		} {
			status, headers, body := request(t, instance, http.MethodGet, path, "",
				map[string]string{"X-Auth-Token": denied.token})
			requireNovaFault(t, denied.status, denied.kind, status, headers, body)
		}
	}
	for _, path := range []string{
		computePath + "/servers/%2564" + fixtureServerID[1:] + "/os-instance-actions",
		canonicalPath + "/%2572" + creation.RequestID[1:],
	} {
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
	}
}
