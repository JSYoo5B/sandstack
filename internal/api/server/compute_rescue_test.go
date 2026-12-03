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

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L42-L105
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4908-L4983
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L4880-L4975
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L90-L92
func TestGophercloudRescuesAndUnrescuesServer(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)

	password, rescueErr := servers.Rescue(ctx, clients.compute, serverID, servers.RescueOpts{}).Extract()

	require.NoError(t, rescueErr)
	assert.Len(t, password, 12)
	waitForServer(t, clients.compute, serverID, "RESCUE")
	rescued, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "rescued", rescued.VmState)
	assert.Equal(t, servers.PowerState(servers.RUNNING), rescued.PowerState)
	assert.Empty(t, rescued.TaskState)
	listed := listComputeServers(t, clients.compute, "RESCUE")
	require.Len(t, listed, 1)
	assert.Equal(t, serverID, listed[0].ID)
	repeatErr := servers.Rescue(ctx, clients.compute, serverID, servers.RescueOpts{}).Err
	assert.True(t, gophercloud.ResponseCodeIs(repeatErr, http.StatusConflict), "%v", repeatErr)

	unrescueErr := servers.Unrescue(ctx, clients.compute, serverID).ExtractErr()

	require.NoError(t, unrescueErr)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	unrescued, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "active", unrescued.VmState)
	assert.Equal(t, servers.PowerState(servers.RUNNING), unrescued.PowerState)
	pages, err := instanceactions.List(clients.compute, serverID, nil).AllPages(ctx)
	require.NoError(t, err)
	actions, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)
	require.Len(t, actions, 3)
	assert.Equal(t, "unrescue", actions[0].Action)
	assert.Equal(t, "rescue", actions[1].Action)

	password, rescueErr = servers.Rescue(ctx, clients.compute, serverID, servers.RescueOpts{
		AdminPass: "chosen-password", RescueImageRef: fixtureImageID,
	}).Extract()

	require.NoError(t, rescueErr)
	assert.Equal(t, "chosen-password", password)
	waitForServer(t, clients.compute, serverID, "RESCUE")
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L62-L80
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4945-L4963
func TestGophercloudRescueRejectsVolumeBackedServer(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
			BootIndex: 0, DeleteOnTermination: false,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")

	rescueErr := servers.Rescue(ctx, clients.compute, created.ID, servers.RescueOpts{}).Err

	assert.True(t, gophercloud.ResponseCodeIs(rescueErr, http.StatusBadRequest), "%v", rescueErr)
	server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", server.Status)
}

func TestNovaRescueWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	serverPath := computePath + "/servers/" + serverID
	action := func(body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, serverPath+"/action", body, auth)
	}
	detail := func() map[string]any {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, serverPath, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Server map[string]any `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Server
	}
	faultMessage := func(kind string, body []byte) string {
		t.Helper()
		var faults map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(body, &faults))
		return faults[kind].Message
	}
	actionName := func(headers http.Header) string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet,
			serverPath+"/os-instance-actions/"+headers.Get("X-Openstack-Request-Id"), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			InstanceAction struct {
				Action string `json:"action"`
			} `json:"instanceAction"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.InstanceAction.Action
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L42-L55
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L87-L95
	for _, body := range []string{`{"rescue":null}`, `{"unrescue":null}`} {
		status, headers, response := request(t, instance, http.MethodPost,
			computePath+"/servers/00000000-0000-4000-8000-000000000000/action", body, auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, response)
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/rescue.py#L18-L32
	for _, body := range []string{
		`{"rescue":"now"}`,
		`{"rescue":{"ignored":true}}`,
		`{"rescue":{"adminPass":null}}`,
		`{"rescue":{"adminPass":1}}`,
		`{"rescue":{"rescue_image_ref":null}}`,
		`{"rescue":{"rescue_image_ref":"not-a-uuid"}}`,
	} {
		status, headers, response := action(body)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, response)
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4974-L4983
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L330-L346
	status, headers, body := action(`{"unrescue":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Equal(t, "Cannot 'unrescue' instance "+serverID+" while it is in vm_state active",
		faultMessage("conflictingRequest", body))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4918-L4927
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1596-L1597
	missingImage := "00000000-0000-4000-8000-0000000000ff"
	status, headers, body = action(`{"rescue":{"rescue_image_ref":"` + missingImage + `"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Equal(t, "Requested rescue image '"+missingImage+"' is not supported", faultMessage("badRequest", body))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L247-L253
	require.Equal(t, http.StatusAccepted, responseStatus(action(`{"lock":null}`)))
	status, headers, body = action(`{"rescue":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Equal(t, "Instance "+serverID+" is locked", faultMessage("conflictingRequest", body))
	require.Equal(t, http.StatusAccepted, responseStatus(action(`{"unlock":null}`)))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L82-L85
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/rescue.py#L44-L52
	status, headers, body = action(`{"rescue":null}`)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var rescued map[string]any
	require.NoError(t, json.Unmarshal(body, &rescued))
	require.Equal(t, []string{"adminPass"}, mapKeys(rescued))
	assert.IsType(t, "", rescued["adminPass"])
	assert.Len(t, rescued["adminPass"], 12)
	assert.Equal(t, "rescue", actionName(headers))
	server := detail()
	assert.Equal(t, "RESCUE", server["status"])
	assert.Equal(t, "rescued", server["OS-EXT-STS:vm_state"])
	assert.Equal(t, float64(1), server["OS-EXT-STS:power_state"])
	assert.Nil(t, server["OS-EXT-STS:task_state"])
	status, _, body = request(t, instance, http.MethodGet, computePath+"/servers/detail?status=RESCUE", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), serverID)

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2884-L2892
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3457-L3459
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3676-L3678
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3699-L3701
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4571-L4573
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4852-L4889
	notRescuable := func(method string) string {
		return "Cannot '" + method + "' instance " + serverID + " while it is in vm_state rescued"
	}
	for _, tt := range []struct {
		body    string
		message string
	}{
		{body: `{"rescue":null}`, message: notRescuable("rescue")},
		{body: `{"resize":{"flavorRef":"2"}}`, message: notRescuable("resize")},
		{body: `{"createImage":{"name":"snap"}}`, message: notRescuable("createImage")},
		{body: `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`, message: notRescuable("rebuild")},
		{body: `{"shelve":null}`, message: notRescuable("shelve")},
		{body: `{"os-start":null}`},
		{body: `{"os-stop":null}`},
		{body: `{"reboot":{"type":"HARD"}}`},
		{body: `{"pause":null}`},
		{body: `{"suspend":null}`},
	} {
		status, headers, body := action(tt.body)
		requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
		if tt.message != "" {
			assert.Equal(t, tt.message, faultMessage("conflictingRequest", body), tt.body)
		}
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5226-L5230
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5496-L5501
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5567-L5570
	for _, tt := range []struct {
		path string
		body string
	}{
		{path: serverPath + "/metadata", body: `{"metadata":{"role":"web"}}`},
		{path: serverPath + "/os-volume_attachments", body: `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`},
		{path: serverPath + "/os-interface", body: `{"interfaceAttachment":{}}`},
	} {
		status, headers, body := request(t, instance, http.MethodPost, tt.path, tt.body, auth)
		requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5040-L5044
	status, _, body = action(`{"os-getConsoleOutput":{}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3352
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5046
	status, _, body = request(t, instance, http.MethodPut, serverPath, `{"server":{"name":"renamed"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	for _, body := range []string{
		`{"lock":null}`, `{"unlock":null}`,
		`{"removeSecurityGroup":{"name":"default"}}`, `{"addSecurityGroup":{"name":"default"}}`,
	} {
		status, _, response := action(body)
		assert.Equal(t, http.StatusAccepted, status, "%s: %s", body, response)
	}
	server = detail()
	assert.Equal(t, "RESCUE", server["status"])
	assert.Equal(t, "renamed", server["name"])

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L87-L105
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/rescue.py#L35-L42
	status, headers, body = action(`{"unrescue":{"ignored":true}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "unrescue", actionName(headers))
	server = detail()
	assert.Equal(t, "ACTIVE", server["status"])
	assert.Equal(t, "active", server["OS-EXT-STS:vm_state"])

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L50-L51
	status, _, body = action(`{"rescue":{"adminPass":"chosen-password","rescue_image_ref":"` + fixtureImageID + `"}}`)

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"adminPass":"chosen-password"}`, string(body))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2818-L2821
	status, _, body = request(t, instance, http.MethodDelete, serverPath, "", auth)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L62-L80
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4945-L4963
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L518-L519
func TestNovaRescueVolumeBackedWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
			BootIndex: 0, DeleteOnTermination: false,
		}},
	}, nil).Extract()
	require.NoError(t, err)

	status, headers, body := request(t, instance, http.MethodPost,
		computePath+"/servers/"+created.ID+"/action", `{"rescue":{}}`, auth)

	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	var faults map[string]struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(body, &faults))
	assert.Equal(t, "Instance "+created.ID+" cannot be rescued: Cannot rescue a volume-backed instance",
		faults["badRequest"].Message)
}
