package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/schedulerstats"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/schedulerstats/requests.go
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/scheduler_stats.py#L41-L63
func TestGophercloudListsPoolsWithCapacityOfExistingVolumes(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	list := func() schedulerstats.StoragePool {
		pages, err := schedulerstats.List(client, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
		require.NoError(t, err)
		pools, err := schedulerstats.ExtractStoragePools(pages)
		require.NoError(t, err)
		require.Len(t, pools, 1)
		return pools[0]
	}
	before := list()

	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 3}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+created.ID+"/complete-create")
	_, err = snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: created.ID}).Extract()
	require.NoError(t, err)
	after := list()

	assert.Equal(t, "sandstack@sandstack#sandstack", after.Name)
	assert.Equal(t, "sandstack", after.Capabilities.VolumeBackendName)
	assert.Equal(t, "20.0", after.Capabilities.MaxOverSubscriptionRatio)
	assert.Equal(t, before.Capabilities.AllocatedCapacityGB+3, after.Capabilities.AllocatedCapacityGB)
	assert.Equal(t, before.Capabilities.ProvisionedCapacityGB+6, after.Capabilities.ProvisionedCapacityGB)
	assert.Equal(t, before.Capabilities.FreeCapacityGB-6, after.Capabilities.FreeCapacityGB)
	assert.Equal(t, before.Capabilities.TotalVolumes+2, after.Capabilities.TotalVolumes)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/scheduler_stats.py#L41-L63
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/host_manager.py#L799-L848
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L527
func TestVolumePoolFiltersByMicroversionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/scheduler-stats/get_pools"
	matched := `{"pools":[{"name":"sandstack@sandstack#sandstack"}]}`
	empty := `{"pools":[]}`

	for _, test := range []struct {
		name, version, query, body string
		status                     int
	}{
		{name: "unfiltered", version: "3.0", body: matched, status: http.StatusOK},
		{name: "filters ignored before 3.28", version: "3.27", query: "name=other", body: matched, status: http.StatusOK},
		{name: "name", version: "3.28", query: "name=other", body: empty, status: http.StatusOK},
		{name: "capability", version: "3.30", query: "multiattach=true", body: matched, status: http.StatusOK},
		{name: "capability mismatch", version: "3.30", query: "total_volumes=999", body: empty, status: http.StatusOK},
		{name: "capability rejected", version: "3.31", query: "multiattach=true", status: http.StatusBadRequest,
			body: `{"badRequest":{"code":400,"message":"Invalid filters multiattach are found in query options."}}`},
		{name: "all_tenants dropped", version: "3.31", query: "all_tenants=1", body: matched, status: http.StatusOK},
		{name: "volume type ignored", version: "3.34", query: "volume_type=none", body: matched, status: http.StatusOK},
		{name: "volume type", version: "3.35", query: "volume_type=standard", status: http.StatusInternalServerError,
			body: `{"computeFault":{"code":500,"message":"The server has either erred or is incapable of performing ` +
				`the requested operation."}}`},
		{name: "volume type without a pool", version: "3.35", query: "name=other&volume_type=standard", body: empty,
			status: http.StatusOK},
		{name: "unknown volume type", version: "3.35", query: "volume_type=none", status: http.StatusNotFound,
			body: `{"itemNotFound":{"code":404,"message":"Volume type with name none could not be found."}}`},
		{name: "detail", version: "3.0", query: "detail=maybe", status: http.StatusBadRequest,
			body: `{"badRequest":{"code":400,"message":"Value 'maybe' for 'detail' is not a boolean."}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume " + test.version,
			}

			body := f.send(t, http.MethodGet, path+"?"+test.query, "", headers, test.status)

			assert.JSONEq(t, test.body, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/capabilities_filter.py
func TestVolumeSchedulingMatchesTypeExtraSpecsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject

	for name, test := range map[string]struct {
		specs, status string
	}{
		"matching": {
			specs:  `{"volume_backend_name":"sandstack","capabilities:multiattach":"<is> True","other:key":"x"}`,
			status: "creating",
		},
		"other-backend": {specs: `{"volume_backend_name":"lvm"}`, status: "error"},
	} {
		t.Run(name, func(t *testing.T) {
			f.send(t, http.MethodPost, base+"/types",
				`{"volume_type":{"name":"`+name+`","extra_specs":`+test.specs+`}}`, f.admin, http.StatusOK)
			var created struct {
				Volume struct {
					ID string `json:"id"`
				} `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/volumes",
				`{"volume":{"size":1,"volume_type":"`+name+`"}}`, f.admin, http.StatusAccepted), &created))

			body := f.send(t, http.MethodGet, base+"/volumes/"+created.Volume.ID, "", f.admin, http.StatusOK)

			assert.Contains(t, string(body), `"status":"`+test.status+`"`)
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/capabilities.py#L39-L55
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/hosts.py
func TestVolumeHostsAndCapabilitiesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	f.send(t, http.MethodPost, base+"/volumes", `{"volume":{"size":2}}`, f.admin, http.StatusAccepted)

	var listed struct {
		Hosts []map[string]string `json:"hosts"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, base+"/os-hosts", "", f.admin, http.StatusOK), &listed))
	require.Len(t, listed.Hosts, 3)
	assert.Equal(t, "sandstack@sandstack", listed.Hosts[1]["host_name"])
	assert.Equal(t, "cinder-volume", listed.Hosts[1]["service"])
	assert.Equal(t, "available", listed.Hosts[1]["service-status"])
	assert.JSONEq(t, `{"hosts":[]}`,
		string(f.send(t, http.MethodGet, base+"/os-hosts?zone=other", "", f.admin, http.StatusOK)))

	var shown struct {
		Host []map[string]map[string]string `json:"host"`
	}
	data := f.send(t, http.MethodGet, base+"/os-hosts/sandstack@sandstack", "", f.admin, http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &shown))
	require.NotEmpty(t, shown.Host)
	assert.Equal(t, "(total)", shown.Host[0]["resource"]["project"])
	assert.Contains(t, string(data), `"project":"`+f.adminProject+`","volume_count":"1","total_volume_gb":"2"`)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Service cinder-volume could not be found on host x."}}`,
		string(f.send(t, http.MethodGet, base+"/os-hosts/x", "", f.admin, http.StatusNotFound)))

	host := base + "/os-hosts/sandstack@sandstack"
	assert.JSONEq(t, `{}`, string(f.send(t, http.MethodPut, host, `{}`, f.admin, http.StatusOK)))
	f.send(t, http.MethodPut, host, `{"status":"enable"}`, f.admin, http.StatusInternalServerError)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid update setting: 'power'"}}`,
		string(f.send(t, http.MethodPut, host, `{"power":"on"}`, f.admin, http.StatusBadRequest)))
	f.send(t, http.MethodPut, host, `{"status":"off"}`, f.admin, http.StatusBadRequest)
	f.send(t, http.MethodPut, base+"/os-hosts/x", `{}`, f.admin, http.StatusNotFound)

	capabilities := f.send(t, http.MethodGet, base+"/capabilities/sandstack", "", f.admin, http.StatusOK)
	assert.Contains(t, string(capabilities),
		`"namespace":"OS::Storage::Capabilities::cinder-volume.sandstack@sandstack"`)
	assert.Contains(t, string(capabilities), `"replication_targets":[]`)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Can't find service: other"}}`,
		string(f.send(t, http.MethodGet, base+"/capabilities/other", "", f.admin, http.StatusNotFound)))
}

func TestVolumeSchedulerAndHostReadsAreAdminOnlyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project

	for path, rule := range map[string]string{
		"/scheduler-stats/get_pools": "scheduler_extension:scheduler_stats:get_pools",
		"/capabilities/sandstack":    "volume_extension:capabilities",
		"/os-hosts":                  "volume_extension:hosts",
		"/os-hosts/sandstack":        "volume_extension:hosts",
	} {
		assertCinderPolicyRefusal(t, f.send(t, http.MethodGet, base+path, "", f.owner, http.StatusForbidden), rule)
	}
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":"User does not have admin privileges"}}`,
		string(f.send(t, http.MethodPut, base+"/os-hosts/x", `{}`, f.owner, http.StatusForbidden)))
}
