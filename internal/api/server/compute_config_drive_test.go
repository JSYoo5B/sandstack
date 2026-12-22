package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L707-L720
func TestNovaConfigDriveWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectPath := computePath + "/" + routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := issueAdminToken(t, instance, "").ID
	create := func(value string) (int, http.Header, []byte) {
		t.Helper()
		body := `{"server":{"name":"web","imageRef":"` + fixtureImageID + `","flavorRef":"1","config_drive":` +
			value + `}}`
		return request(t, instance, http.MethodPost, projectPath+"/servers", body, auth)
	}

	for _, value := range []string{`null`, `1`, `""`, `"t"`} {
		status, headers, response := create(value)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, response)
	}
	for value, expected := range map[string]string{
		`true`: `"True"`, `"Yes"`: `"True"`, `false`: `""`, `"False"`: `""`,
	} {
		status, _, response := create(value)
		require.Equal(t, http.StatusAccepted, status, string(response))
		var created wireCreatedServer
		require.NoError(t, json.Unmarshal(response, &created))
		var id string
		require.NoError(t, json.Unmarshal(created.Server["id"], &id))

		status, _, response = request(t, instance, http.MethodGet, projectPath+"/servers/"+id, "", auth)

		require.Equal(t, http.StatusOK, status, string(response))
		assert.Contains(t, string(response), `"config_drive":`+expected, value)
		status, _, response = computeVersionCall(t, instance, admin, "2.1", http.MethodGet,
			"/servers?all_tenants=1&config_drive=True", "")
		require.Equal(t, http.StatusOK, status, string(response))
		assert.Equal(t, expected == `"True"`, strings.Contains(string(response), id), value)
	}
}

func TestGophercloudBootsNovaServerWithConfigDrive(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	enabled := true

	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", ConfigDrive: &enabled,
	}, nil).Extract()
	require.NoError(t, err)

	var server struct {
		ConfigDrive string `json:"config_drive"`
	}
	require.NoError(t, servers.Get(t.Context(), clients.compute, created.ID).ExtractInto(&server))
	assert.Equal(t, "True", server.ConfigDrive)
}
