package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/manageablevolumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/manageablevolumes/requests.go#L49-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_manage.py#L32-L39
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_manage.py#L107-L108
func TestGophercloudManageExistingVolumeRefusedByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	valid := manageablevolumes.ManageExistingOpts{
		Host: "host@lvm#pool", Ref: map[string]string{"source-name": "lv"}, Name: "managed",
	}

	for _, test := range []struct {
		name         string
		microversion string
		opts         manageablevolumes.ManageExistingOpts
		status       int
	}{
		{name: "schema before version", microversion: "3.0", opts: manageablevolumes.ManageExistingOpts{Host: "host1"},
			status: http.StatusBadRequest},
		{name: "below 3.8", microversion: "3.7", opts: valid, status: http.StatusNotFound},
		{name: "at 3.8", microversion: "3.8", opts: valid, status: http.StatusForbidden},
		{name: "cluster at 3.16", microversion: "3.16", status: http.StatusForbidden,
			opts: manageablevolumes.ManageExistingOpts{Cluster: "cluster1", Ref: map[string]string{"source-name": "lv"}}},
		{name: "latest", microversion: "latest", opts: valid, status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
				Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
			})
			require.NoError(t, err)
			storage.Microversion = test.microversion

			_, err = manageablevolumes.ManageExisting(t.Context(), storage, test.opts).Extract()

			require.Error(t, err)
			assert.True(t, gophercloud.ResponseCodeIs(err, test.status), "%v", err)
		})
	}
}
