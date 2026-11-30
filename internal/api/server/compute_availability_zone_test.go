package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/availabilityzones"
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
	forcedStatus, _ := create(`"nova:compute-1"`)
	acceptedStatus, acceptedBody := create(`"nova"`)

	assert.Equal(t, http.StatusBadRequest, unknownStatus)
	assert.JSONEq(t,
		`{"badRequest":{"code":400,"message":"The requested availability zone is not available"}}`,
		string(unknownBody))
	assert.Equal(t, http.StatusBadRequest, blankStatus)
	assert.Equal(t, http.StatusBadRequest, forcedStatus)
	assert.Equal(t, http.StatusAccepted, acceptedStatus, "%s", acceptedBody)
}
