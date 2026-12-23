package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L78-L100
func TestComputeCreateEchoesRequestedSecurityGroupsWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	web, err := groups.Create(t.Context(), clients.network, groups.CreateOpts{Name: "web"}).Extract()
	require.NoError(t, err)
	for _, test := range []struct{ requested, echoed string }{
		{requested: "", echoed: `[{"name":"default"}]`},
		{requested: `[]`, echoed: `[]`},
		{
			requested: `[{"name":"` + web.ID + `"},{"name":"default"},{"name":"` + web.ID + `"}]`,
			echoed:    `[{"name":"` + web.ID + `"},{"name":"default"},{"name":"` + web.ID + `"}]`,
		},
		{requested: `[{"name":"web"},{}]`, echoed: `[{"name":"web"},{}]`},
	} {
		field := ""
		if test.requested != "" {
			field = `,"security_groups":` + test.requested
		}

		status, _, body := computeCall(t, instance, clients.compute.Token(), http.MethodPost, "/servers",
			`{"server":{"name":"s","imageRef":"`+fixtureImageID+`","flavorRef":"1",`+
				`"networks":[{"uuid":"`+fixtureNetworkID+`"}]`+field+`}}`)

		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var created struct {
			Server struct {
				SecurityGroups json.RawMessage `json:"security_groups"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		assert.JSONEq(t, test.echoed, string(created.Server.SecurityGroups), test.requested)
	}
}
