package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/availabilityzones"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/availability_zone.py#L63-L113
func TestNovaAvailabilityZoneDetailForAdministrator(t *testing.T) {
	instance := startServer(t, "")
	issued := issueAdminToken(t, instance, "")
	token := issued.ID
	base := computePath + "/" + issued.Project.ID
	admin := &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: token},
		Endpoint:       instance.URL + base + "/", Type: "compute",
	}

	pages, err := availabilityzones.ListDetail(admin).AllPages(t.Context())
	require.NoError(t, err)
	zones, err := availabilityzones.ExtractAvailabilityZones(pages)
	require.NoError(t, err)

	require.Len(t, zones, 2)
	assert.Equal(t, "internal", zones[0].ZoneName)
	assert.Equal(t, "nova", zones[1].ZoneName)
	require.Len(t, zones[0].Hosts, 1)
	for _, services := range zones[0].Hosts {
		assert.Contains(t, services, "nova-conductor")
		assert.Contains(t, services, "nova-scheduler")
	}
	for _, services := range zones[1].Hosts {
		assert.True(t, services["nova-compute"].Active)
		assert.True(t, services["nova-compute"].Available)
	}

	status, _, data := request(t, instance, http.MethodGet, base+"/os-availability-zone/detail", "",
		map[string]string{"X-Auth-Token": token})
	require.Equal(t, http.StatusOK, status, "%s", data)
	var body struct {
		Zones []struct {
			Hosts map[string]map[string]map[string]any `json:"hosts"`
		} `json:"availabilityZoneInfo"`
	}
	require.NoError(t, json.Unmarshal(data, &body))
	require.Len(t, body.Zones, 2)
	for _, services := range body.Zones[1].Hosts {
		assert.Regexp(t, `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}$`, services["nova-compute"]["updated_at"])
	}
}
