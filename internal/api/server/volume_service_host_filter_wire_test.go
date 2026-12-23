package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L699-L726
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L815-L818
func TestVolumeServiceHostFilterWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/os-services?host="
	binaries := func(host string) []string {
		var listed struct {
			Services []struct {
				Binary string `json:"binary"`
			} `json:"services"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, path+host, "", f.admin, http.StatusOK), &listed))
		names := []string{}
		for _, service := range listed.Services {
			names = append(names, service.Binary)
		}
		return names
	}
	all := []string{"cinder-scheduler", "cinder-volume", "cinder-backup"}

	assert.ElementsMatch(t, all, binaries("sandstack"))
	assert.ElementsMatch(t, all, binaries(""))
	assert.Equal(t, []string{"cinder-volume"}, binaries("sandstack%40sandstack"))
	assert.Empty(t, binaries("sandstack%40sandstack%23sandstack"))
	assert.Empty(t, binaries("sand"))
}
