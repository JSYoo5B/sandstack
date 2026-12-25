package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	autoTopologyPath      = networkPath + "/v2.0/auto-allocated-topology/"
	defaultSubnetPoolV4ID = "3f0c5b7e-6d2a-4c19-8e4b-7a1d9c5e2f60"
	defaultSubnetPoolV6ID = "b81e4d2f-59c7-4a36-9f0d-2c6e8b3a7d15"
)

type autoAllocationFixture struct {
	instance *httptest.Server
	admin    string
	member   string
	project  string
}

func newAutoAllocationFixture(t *testing.T) autoAllocationFixture {
	t.Helper()
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	provider := authenticate(t, instance)
	return autoAllocationFixture{
		instance: instance,
		admin:    issueAdminToken(t, instance, "").ID,
		member:   provider.Token(),
		project:  routerProjectID(t, provider),
	}
}

func clearNetworkDefaults(t *testing.T, instance *httptest.Server) {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	for _, id := range []string{defaultSubnetPoolV4ID, defaultSubnetPoolV6ID} {
		status, body := networkPolicySend(t, instance, http.MethodDelete, networkPath+"/v2.0/subnetpools/"+id, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, body := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+externalNetworkID,
		`{"network":{"is_default":false}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
}

func (f autoAllocationFixture) send(t *testing.T, method, path, body, token string, status int) []byte {
	t.Helper()
	got, data := networkPolicySend(t, f.instance, method, path, body, token)
	require.Equal(t, status, got, "%s", data)
	return data
}

func (f autoAllocationFixture) markDefaults(t *testing.T) {
	t.Helper()
	f.send(t, http.MethodPut, networksPath+"/"+externalNetworkID,
		`{"network":{"is_default":true}}`, f.admin, http.StatusOK)
	f.send(t, http.MethodPost, networkPath+"/v2.0/subnetpools",
		`{"subnetpool":{"name":"default4","prefixes":["10.64.0.0/16"],"default_prefixlen":26,`+
			`"is_default":true,"shared":true}}`, f.admin, http.StatusCreated)
}

func (f autoAllocationFixture) topology(t *testing.T) string {
	t.Helper()
	data := f.send(t, http.MethodGet, autoTopologyPath+f.project, "", f.member, http.StatusOK)
	var response struct {
		Topology struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		} `json:"auto_allocated_topology"`
	}
	require.NoError(t, json.Unmarshal(data, &response))
	assert.Equal(t, f.project, response.Topology.ProjectID)
	return response.Topology.ID
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/auto_allocate/db.py
func TestNeutronAutoAllocatedTopologyRequirementsWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	noExternal := neutronError("AutoAllocationFailure", "Deployment error: No default router:external network.")

	for _, path := range []string{f.project, f.project + "?fields=dry-run", "None"} {
		assert.JSONEq(t, noExternal,
			string(f.send(t, http.MethodGet, autoTopologyPath+path, "", f.member, http.StatusConflict)))
	}
	assert.JSONEq(t, noExternal,
		string(f.send(t, http.MethodDelete, autoTopologyPath+f.project, "", f.member, http.StatusConflict)))

	f.send(t, http.MethodPut, networksPath+"/"+externalNetworkID,
		`{"network":{"is_default":true}}`, f.admin, http.StatusOK)

	assert.JSONEq(t, neutronError("AutoAllocationFailure", "Deployment error: No default subnetpools defined."),
		string(f.send(t, http.MethodGet, autoTopologyPath+f.project+"?fields=dry-run", "", f.member,
			http.StatusConflict)))
	assert.JSONEq(t,
		neutronError("AutoAllocationFailure", "Deployment error: Unable to provide project private network."),
		string(f.send(t, http.MethodGet, autoTopologyPath+f.project, "", f.member, http.StatusConflict)))
	assert.JSONEq(t, neutronError("BadRequest", "Bad auto_allocate request: Unrecognized field."),
		string(f.send(t, http.MethodGet, autoTopologyPath+f.project+"?fields=id", "", f.member,
			http.StatusBadRequest)))
	assert.JSONEq(t, neutronError("NotAuthorized", "Not authorized."),
		string(f.send(t, http.MethodGet, autoTopologyPath+"another", "", f.member, http.StatusForbidden)))
}

func TestNeutronKeepsOneDefaultExternalNetworkWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.markDefaults(t)

	data := f.send(t, http.MethodPost, networksPath,
		`{"network":{"router:external":true,"is_default":true}}`, f.admin, http.StatusConflict)

	assert.JSONEq(t, neutronError("DefaultExternalNetworkExists",
		"A default external network already exists: "+externalNetworkID+"."), string(data))
	f.send(t, http.MethodPost, networksPath, `{"network":{"is_default":true}}`, f.member, http.StatusForbidden)
}

func TestNeutronBuildsAndDeletesAutoAllocatedTopologyWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.markDefaults(t)

	dryRun := f.send(t, http.MethodGet, autoTopologyPath+f.project+"?fields=dry-run", "", f.member, http.StatusOK)
	network := f.topology(t)

	assert.JSONEq(t, `{"auto_allocated_topology":{"id":"dry-run=pass","project_id":"`+f.project+`"}}`,
		string(dryRun))
	assert.Equal(t, network, f.topology(t))
	var shown struct {
		Network struct {
			Name    string   `json:"name"`
			AdminUp bool     `json:"admin_state_up"`
			Subnets []string `json:"subnets"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, networksPath+"/"+network, "", f.member, http.StatusOK), &shown))
	assert.Equal(t, "auto_allocated_network", shown.Network.Name)
	assert.True(t, shown.Network.AdminUp)
	require.Len(t, shown.Network.Subnets, 1)
	routers := f.send(t, http.MethodGet, networkPath+"/v2.0/routers?name=auto_allocated_router", "",
		f.member, http.StatusOK)
	assert.Contains(t, string(routers), externalNetworkID)

	f.send(t, http.MethodDelete, autoTopologyPath+f.project, "", f.member, http.StatusNoContent)

	f.send(t, http.MethodGet, networksPath+"/"+network, "", f.member, http.StatusNotFound)
	assert.JSONEq(t, `{"routers":[]}`, string(f.send(t, http.MethodGet,
		networkPath+"/v2.0/routers?name=auto_allocated_router", "", f.member, http.StatusOK)))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py
func TestNovaAutoNetworksUseAutoAllocatedTopologyWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.send(t, http.MethodDelete, networksPath+"/43d92fea-ce36-4d02-aba4-29806839f902", "", f.member, http.StatusNoContent)
	boot := `{"server":{"name":"web","flavorRef":"1","imageRef":"` + fixtureImageID + `","networks":"auto"}}`
	status, _, refused := computeVersionCall(t, f.instance, f.member, "2.37", http.MethodPost, "/servers", boot)

	require.Equal(t, http.StatusBadRequest, status, "%s", refused)
	assert.Contains(t, string(refused), "Unable to automatically allocate a network for project "+f.project)

	f.markDefaults(t)
	status, _, accepted := computeVersionCall(t, f.instance, f.member, "2.37", http.MethodPost, "/servers", boot)

	require.Equal(t, http.StatusAccepted, status, "%s", accepted)
	ports := f.send(t, http.MethodGet, networkPath+"/v2.0/ports?device_owner=compute:nova", "",
		f.member, http.StatusOK)
	assert.Contains(t, string(ports), f.topology(t))
}
