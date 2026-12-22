package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L56-L122
func TestGophercloudListsBlockStorageServices(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)

	pages, err := services.List(client, services.ListOpts{Host: "sandstack"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := services.ExtractServices(pages)
	require.NoError(t, err)

	require.Len(t, listed, 3)
	assert.Equal(t, "cinder-volume", listed[1].Binary)
	assert.Equal(t, "sandstack@sandstack", listed[1].Host)
	assert.Equal(t, "enabled", listed[1].Status)
	assert.Equal(t, "up", listed[1].State)
	assert.Equal(t, "disabled", listed[1].ReplicationStatus)
	assert.False(t, listed[1].UpdatedAt.IsZero())
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L56-L122
func TestBlockStorageServiceFieldsByMicroversionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/os-services?binary=cinder-volume&host=sandstack@sandstack"

	for _, test := range []struct {
		version              string
		cluster, backendInfo bool
	}{
		{"3.0", false, false},
		{"3.7", true, false},
		{"3.49", true, true},
	} {
		t.Run(test.version, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume " + test.version,
			}

			data := f.send(t, http.MethodGet, path, "", headers, http.StatusOK)

			var listed struct {
				Services []map[string]any `json:"services"`
			}
			require.NoError(t, json.Unmarshal(data, &listed))
			require.Len(t, listed.Services, 1)
			service := listed.Services[0]
			_, hasCluster := service["cluster"]
			_, hasBackend := service["backend_state"]
			assert.Equal(t, test.cluster, hasCluster)
			assert.Equal(t, test.backendInfo, hasBackend)
			assert.Equal(t, false, service["frozen"])
			assert.Nil(t, service["disabled_reason"])
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L243-L325
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/services.py#L20-L44
func TestBlockStorageServiceDisableWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	put := func(action, body string, status int) string {
		return string(f.send(t, http.MethodPut, base+"/os-services/"+action, body, f.admin, status))
	}
	list := func() string {
		return string(f.send(t, http.MethodGet, base+"/os-services?binary=cinder-volume", "", f.admin, http.StatusOK))
	}
	body := `{"host":"sandstack","binary":"cinder-volume"}`

	assert.JSONEq(t, `{"host":"sandstack","service":"","binary":"cinder-volume","status":"disabled","disabled":true}`,
		put("disable", body, http.StatusOK))
	assert.Contains(t, list(), `"status":"enabled"`)
	assert.JSONEq(t, `{"host":"sandstack","service":"cinder-volume","binary":"","status":"disabled",`+
		`"disabled":true,"disabled_reason":"maintenance"}`,
		put("disable-log-reason",
			`{"host":"sandstack","service":"cinder-volume","disabled_reason":"maintenance"}`, http.StatusOK))
	put("enable", body, http.StatusOK)

	assert.Contains(t, list(), `"status":"disabled"`)
	assert.Contains(t, list(), `"disabled_reason":"maintenance"`)
	assert.JSONEq(t, `{"pools":[]}`, string(f.send(t, http.MethodGet, base+"/scheduler-stats/get_pools",
		"", f.admin, http.StatusOK)))
	hosts := f.send(t, http.MethodGet, base+"/os-hosts", "", f.admin, http.StatusOK)
	assert.NotContains(t, string(hosts), "cinder-volume")
	f.send(t, http.MethodGet, base+"/os-hosts/sandstack", "", f.admin, http.StatusNotFound)

	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Service nova-compute could not be found on host x."}}`,
		put("enable", `{"host":"x","binary":"nova-compute"}`, http.StatusNotFound))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Host field is missing."),
		put("disable", `{"binary":"cinder-volume"}`, http.StatusBadRequest))
	put("disable", `{"host":"sandstack"}`, http.StatusBadRequest)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2228-L2343
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L4709-L4766
func TestBlockStorageBackendFreezeThawFailoverWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	put := func(action, body string, status int) string {
		return string(f.send(t, http.MethodPut, base+"/os-services/"+action, body, f.admin, status))
	}
	host := `{"host":"sandstack@sandstack"}`
	unchanged := "Invalid input received: No service could be changed: "

	assert.JSONEq(t, cinderBadRequest(unchanged+"frozen in ['sandstack@sandstack'] must be True to failover."),
		put("thaw", host, http.StatusBadRequest))
	assert.Empty(t, put("freeze", host, http.StatusOK))
	frozen := string(f.send(t, http.MethodGet, base+"/os-services", "", f.admin, http.StatusOK))
	assert.Contains(t, frozen, `"disabled_reason":"frozen"`)
	assert.Contains(t, frozen, `"frozen":true`)
	assert.JSONEq(t, cinderBadRequest(unchanged+"frozen in ['sandstack@sandstack'] must be False to failover."),
		put("freeze", host, http.StatusBadRequest))
	assert.Empty(t, put("thaw", host, http.StatusOK))
	thawed := string(f.send(t, http.MethodGet, base+"/os-services", "", f.admin, http.StatusOK))
	assert.NotContains(t, thawed, `"status":"disabled"`)

	assert.JSONEq(t, cinderBadRequest(unchanged+"replication_status in ['sandstack@sandstack'] must be "+
		"('enabled', 'failed-over') and must be up to failover."),
		put("failover_host", host, http.StatusBadRequest))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: No service found with host=other"),
		put("freeze", `{"host":"other"}`, http.StatusBadRequest))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Host field is missing."),
		put("freeze", `{"cluster":"c"}`, http.StatusBadRequest))
}

func TestBlockStorageServicesAreAdminOnlyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.project + "/os-services"

	assertCinderPolicyRefusal(t, f.send(t, http.MethodGet, path, "", f.owner, http.StatusForbidden),
		"volume_extension:services:index")
	assertCinderPolicyRefusal(t,
		f.send(t, http.MethodPut, path+"/freeze", `{"host":"sandstack"}`, f.owner, http.StatusForbidden),
		"volume_extension:services:update")
}
