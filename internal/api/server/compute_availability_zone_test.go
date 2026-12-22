package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/availabilityzones"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/availability_zone.py#L37-L58
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/policies/availability_zone.py#L37-L48
func TestGophercloudBootsServerInListedAvailabilityZone(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)

	pages, err := availabilityzones.List(clients.compute).AllPages(ctx)
	require.NoError(t, err)
	zones, err := availabilityzones.ExtractAvailabilityZones(pages)
	require.NoError(t, err)
	require.Len(t, zones, 1)
	selected := zones[0]
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", AvailabilityZone: selected.ZoneName,
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	_, unknownErr := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", AvailabilityZone: "internal",
	}, nil).Extract()
	_, detailErr := availabilityzones.ListDetail(clients.compute).AllPages(ctx)

	assert.Equal(t, "nova", selected.ZoneName)
	assert.True(t, selected.ZoneState.Available)
	assert.Nil(t, selected.Hosts)
	assert.True(t, gophercloud.ResponseCodeIs(unknownErr, http.StatusBadRequest), "%v", unknownErr)
	assert.True(t, gophercloud.ResponseCodeIs(detailErr, http.StatusForbidden), "%v", detailErr)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/availability_zone.py#L108-L128
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/schemas/availability_zone.py#L35-L59
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/policies/availability_zone.py#L24-L49
func TestNovaAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	for _, prefix := range []string{computePath, computePath + "/" + projectID} {
		status, headers, body := request(t, instance, http.MethodGet, prefix+"/os-availability-zone", "", auth)
		detailStatus, detailHeaders, detailBody := request(t, instance, http.MethodGet,
			prefix+"/os-availability-zone/detail", "", auth)

		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t,
			`{"availabilityZoneInfo":[{"zoneName":"nova","zoneState":{"available":true},"hosts":null}]}`,
			string(body))
		require.Equal(t, http.StatusForbidden, detailStatus, "%s", detailBody)
		requireJSON(t, detailHeaders)
		assert.JSONEq(t,
			`{"forbidden":{"code":403,"message":`+
				`"Policy doesn't allow os_compute_api:os-availability-zone:detail to be performed."}}`,
			string(detailBody))
	}
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/servers.py#L766-L798
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
func TestNovaServerCreateAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	auth := map[string]string{"X-Auth-Token": clients.compute.TokenID}
	create := func(zone string) (int, []byte) {
		status, headers, body := request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1","availability_zone":`+zone+`}}`,
			auth)
		requireJSON(t, headers)
		return status, body
	}

	unknownStatus, unknownBody := create(`"internal"`)
	blankStatus, _ := create(`""`)
	forcedStatus, forcedBody := create(`"nova:compute-1"`)
	acceptedStatus, acceptedBody := create(`"nova"`)

	assert.Equal(t, http.StatusBadRequest, unknownStatus)
	assert.JSONEq(t,
		`{"badRequest":{"code":400,"message":"The requested availability zone is not available"}}`,
		string(unknownBody))
	assert.Equal(t, http.StatusBadRequest, blankStatus)
	assert.Equal(t, http.StatusForbidden, forcedStatus)
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":`+
		`"Policy doesn't allow os_compute_api:servers:create:forced_host to be performed."}}`, string(forcedBody))
	assert.Equal(t, http.StatusAccepted, acceptedStatus, "%s", acceptedBody)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/servers.py#L330-L335
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L212
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/results.go#L313-L314
func TestGophercloudShowsServerAvailabilityZone(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")

	shown, showErr := servers.Get(ctx, clients.compute, created.ID).Extract()
	pages, listErr := servers.List(clients.compute, nil).AllPages(ctx)
	require.NoError(t, listErr)
	listed, extractErr := servers.ExtractServers(pages)

	require.NoError(t, showErr)
	require.NoError(t, extractErr)
	assert.Equal(t, created.ID, shown.ID)
	assert.Equal(t, "nova", shown.AvailabilityZone)
	require.Len(t, listed, 2)
	for _, server := range listed {
		assert.Equal(t, "nova", server.AvailabilityZone, server.ID)
	}
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/servers.py#L102-L131
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/servers.py#L330-L335
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L189
func TestNovaServerAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	group, err := servergroups.Create(t.Context(), clients.compute, servergroups.CreateOpts{
		Name: "web", Policies: []string{"anti-affinity"},
	}).Extract()
	require.NoError(t, err)
	placed := bootGroupMember(t, clients.compute, "first", group.ID)
	waitForServer(t, clients.compute, placed, "ACTIVE")
	unscheduled := bootGroupMember(t, clients.compute, "second", group.ID)
	waitForServer(t, clients.compute, unscheduled, "ERROR")
	auth := map[string]string{"X-Auth-Token": clients.compute.TokenID}
	read := func(path string) map[string]any {
		status, headers, body := request(t, instance, http.MethodGet, computePath+path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded
	}
	zones := func(collection map[string]any) map[string]any {
		found := map[string]any{}
		for _, item := range collection["servers"].([]any) {
			server := item.(map[string]any)
			zone, ok := server["OS-EXT-AZ:availability_zone"]
			if ok {
				found[server["id"].(string)] = zone
			}
		}
		return found
	}

	placedShown := read("/servers/" + placed)["server"].(map[string]any)
	unscheduledShown := read("/servers/" + unscheduled)["server"].(map[string]any)
	detail := zones(read("/servers/detail"))
	summary := zones(read("/servers"))

	assert.Equal(t, "nova", placedShown["OS-EXT-AZ:availability_zone"])
	assert.Equal(t, "", unscheduledShown["OS-EXT-AZ:availability_zone"])
	assert.Equal(t, map[string]any{
		fixtureServerID: "nova",
		placed:          "nova",
		unscheduled:     "",
	}, detail)
	assert.Empty(t, summary)
}
