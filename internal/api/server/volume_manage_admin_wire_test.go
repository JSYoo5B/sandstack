package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/manageablevolumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const manageUnsupportedFault = `{"notImplemented":{"code":501,"message":"The requested functionality is not supported."}}`

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_manage.py#L46-L173
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2006-L2132
func TestAdministratorVolumeManageWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	created := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes", `{"volume":{"size":1}}`,
		f.owner, http.StatusAccepted)
	var volume struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(created, &volume))
	encrypted := createWireVolumeType(t, f, `{"volume_type":{"name":"locked"}}`)
	f.send(t, http.MethodPost, base+"/types/"+encrypted+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end"}}`, f.admin, http.StatusOK)

	for _, test := range []struct {
		name, path, version, body string
		status                    int
		response                  string
	}{
		{"known host", "/os-volume-manage", "3.0", `{"volume":{"host":"sandstack@sandstack#pool","ref":"lv"}}`,
			http.StatusNotImplemented, manageUnsupportedFault},
		{"unknown host", "/os-volume-manage", "3.0", `{"volume":{"host":"zz","ref":{}}}`,
			http.StatusBadRequest, cinderBadRequest("Host 'zz' not found")},
		{"unknown cluster", "/manageable_volumes", "3.16", `{"volume":{"cluster":"zz","ref":{}}}`,
			http.StatusBadRequest, cinderBadRequest("Cluster 'zz' not found")},
		{"no host", "/os-volume-manage", "3.15", `{"volume":{"ref":{}}}`,
			http.StatusBadRequest, cinderBadRequest("Invalid input received: Host field is missing.")},
		{"both", "/os-volume-manage", "3.16", `{"volume":{"host":"a","cluster":"b","ref":{}}}`,
			http.StatusBadRequest,
			cinderBadRequest("Invalid input received: One and only one of cluster and host must be set.")},
		{"unknown type", "/os-volume-manage", "3.0", `{"volume":{"host":"zz","ref":{},"volume_type":"no"}}`,
			http.StatusBadRequest, cinderBadRequest("Invalid volume type: Cannot find requested 'no' volume type")},
		{"encrypted type", "/os-volume-manage", "3.0",
			`{"volume":{"host":"zz","ref":{},"volume_type":"locked"}}`, http.StatusBadRequest,
			cinderBadRequest("Invalid volume type: Managing to an encrypted volume type is not supported.")},
		{"already managed", "/os-volume-manage", "3.0",
			`{"volume":{"host":"zz","ref":{"source-name":"volume-` + volume.Volume.ID + `"}}}`,
			http.StatusBadRequest,
			cinderBadRequest("Invalid volume: Unable to manage existing volume. The volume is already managed")},
		{"string source-name", "/os-volume-manage", "3.0", `{"volume":{"host":"zz","ref":"source-name"}}`,
			http.StatusInternalServerError, faultBody("computeFault", 500,
				"The server has either erred or is incapable of performing the requested operation.")},
		{"snapshot unknown volume", "/os-snapshot-manage", "3.0",
			`{"snapshot":{"volume_id":"` + missingVolumeMarker + `","ref":null}}`, http.StatusNotFound,
			faultBody("itemNotFound", 404, "Volume "+missingVolumeMarker+" could not be found.")},
		{"snapshot of another project", "/os-snapshot-manage", "3.0",
			`{"snapshot":{"volume_id":"` + volume.Volume.ID + `","ref":"lv"}}`, http.StatusNotImplemented,
			manageUnsupportedFault},
	} {
		headers := map[string]string{
			"X-Auth-Token":          f.admin["X-Auth-Token"],
			"OpenStack-API-Version": "volume " + test.version,
		}

		status, _, data := request(t, f.instance, http.MethodPost, base+test.path, test.body, headers)

		require.Equal(t, test.status, status, "%s: %s", test.name, data)
		assert.JSONEq(t, test.response, string(data), test.name)
	}

	list := f.send(t, http.MethodGet, base+"/os-volume-manage/detail?host=sandstack", "", f.admin, http.StatusOK)
	assert.JSONEq(t, `{"manageable-volumes":[]}`, string(list))
	list = f.send(t, http.MethodGet, base+"/os-snapshot-manage?host=sandstack", "", f.admin, http.StatusOK)
	assert.JSONEq(t, `{"manageable-snapshots":[]}`, string(list))
	refused := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/os-volume-manage",
		`{"volume":{"host":"sandstack","ref":{}}}`, f.owner, http.StatusForbidden)
	assertCinderPolicyRefusal(t, refused, "volume_extension:volume_manage")

	f.send(t, http.MethodPut, base+"/os-services/disable-log-reason",
		`{"binary":"cinder-volume","host":"sandstack@sandstack"}`, f.admin, http.StatusOK)
	disabled := f.send(t, http.MethodPost, base+"/os-volume-manage", `{"volume":{"host":"sandstack","ref":{}}}`,
		f.admin, http.StatusBadRequest)
	assert.JSONEq(t, cinderBadRequest("Service is unavailable at this time."), string(disabled))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/clusters.py#L93-L150
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L170-L240
func TestAdministratorClusterAndLogReadsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	cluster := func(binary, name string) string {
		return faultBody("itemNotFound", 404,
			"Cluster {'binary': "+binary+", 'name': '"+name+"'} could not be found.")
	}
	entry := func(host, binary string) string {
		return `{"host":"` + host + `","binary":"` + binary + `","levels":{}}`
	}
	api := entry("sandstack", "cinder-api")
	scheduler := entry("sandstack", "cinder-scheduler")
	volume := entry("sandstack@sandstack", "cinder-volume")
	backup := entry("sandstack", "cinder-backup")

	for _, test := range []struct {
		name, path, version, body string
		status                    int
		response                  string
	}{
		{"enable", "/clusters/enable", "3.7", `{"name":"zz"}`, 404, cluster("'cinder-volume'", "zz")},
		{"disable", "/clusters/disable", "3.7", `{"name":"zz","binary":null,"disabled_reason":"r"}`,
			404, cluster("None", "zz")},
		{"all", "/os-services/get-log", "3.32", `{}`, 200,
			`{"log_levels":[` + api + `,` + scheduler + `,` + volume + `,` + backup + `]}`},
		{"api ignores services", "/os-services/get-log", "3.32", `{"binary":"cinder-api"}`, 200,
			`{"log_levels":[` + api + `]}`},
		{"one server", "/os-services/get-log", "3.32", `{"server":"sandstack@sandstack"}`, 200,
			`{"log_levels":[` + volume + `]}`},
		{"unknown server", "/os-services/get-log", "3.32", `{"binary":"cinder-backup","server":"zz"}`, 200,
			`{"log_levels":[]}`},
	} {
		headers := map[string]string{
			"X-Auth-Token":          f.admin["X-Auth-Token"],
			"OpenStack-API-Version": "volume " + test.version,
		}

		status, _, data := request(t, f.instance, http.MethodPut, base+test.path, test.body, headers)

		require.Equal(t, test.status, status, "%s: %s", test.name, data)
		assert.JSONEq(t, test.response, string(data), test.name)
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/manageablevolumes/requests.go#L49-L61
func TestGophercloudAdministratorManageExistingUnknownHost(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "")
	provider := authenticate(t, instance)
	provider.SetToken(admin.ID)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	require.NotNil(t, admin.Project)
	storage.Endpoint = instance.URL + volumePath + "/" + admin.Project.ID + "/"
	storage.ResourceBase = ""
	storage.Microversion = "3.8"

	_, err = manageablevolumes.ManageExisting(t.Context(), storage, manageablevolumes.ManageExistingOpts{
		Host: "host@lvm#pool", Ref: map[string]string{"source-name": "lv"},
	}).Extract()

	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.ErrorContains(t, err, "Host 'host@lvm#pool' not found")
}
