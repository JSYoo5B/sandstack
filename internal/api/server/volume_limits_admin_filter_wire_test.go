package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/limits"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/limits.py#L26-L50
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/used_limits.py#L27-L58
func TestAdminReadsAnotherProjectsVolumeLimitsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	quotas := volumePath + "/" + f.adminProject + "/os-quota-sets/" + f.project
	f.send(t, http.MethodPut, quotas, `{"quota_set":{"volumes":7}}`, f.admin, http.StatusOK)
	own, other := [2]int{10, 0}, [2]int{7, 1}

	for name, test := range map[string]struct {
		project, version, query string
		headers                 map[string]string
		want                    [2]int
	}{
		"project_id":              {f.adminProject, "3.39", "?project_id=" + f.project, f.admin, other},
		"tenant_id":               {f.adminProject, "3.39", "?tenant_id=" + f.project, f.admin, other},
		"project_id wins":         {f.adminProject, "3.39", "?project_id=" + f.project + "&tenant_id=x", f.admin, other},
		"last value wins":         {f.adminProject, "3.39", "?project_id=x&project_id=" + f.project, f.admin, other},
		"no filter":               {f.adminProject, "3.39", "", f.admin, own},
		"before the microversion": {f.adminProject, "3.38", "?project_id=" + f.project, f.admin, own},
		"member":                  {f.project, "3.39", "?project_id=" + f.adminProject, f.owner, other},
	} {
		t.Run(name, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token": test.headers["X-Auth-Token"], "OpenStack-API-Version": "volume " + test.version,
			}

			data := f.send(t, http.MethodGet, volumePath+"/"+test.project+"/limits"+test.query, "", headers, http.StatusOK)

			var shown struct {
				Limits struct {
					Absolute map[string]int `json:"absolute"`
				} `json:"limits"`
			}
			require.NoError(t, json.Unmarshal(data, &shown))
			absolute := shown.Limits.Absolute
			assert.Equal(t, test.want, [2]int{absolute["maxTotalVolumes"], absolute["totalVolumesUsed"]})
		})
	}
}

// Gophercloud's limits.Get takes no options, so the filter goes in the endpoint.
func TestGophercloudAdminReadsAnotherProjectsVolumeLimits(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	client.Microversion = "3.39"

	own, err := limits.Get(t.Context(), client).Extract()
	require.NoError(t, err)
	var other limits.GetResult
	_, err = client.Get(t.Context(), client.ServiceURL("limits")+"?project_id="+f.project, &other.Body, nil)
	require.NoError(t, err)
	filtered, err := other.Extract()

	require.NoError(t, err)
	assert.Zero(t, own.Absolute.TotalVolumesUsed)
	assert.Equal(t, 1, filtered.Absolute.TotalVolumesUsed)
}
