package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/clusters.py#L35-L108
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/resource_common_manage.py#L44-L76
func TestVolumeAdminListWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	const required = "Invalid input received: One and only one of cluster and host must be set."

	for _, test := range []struct {
		method, path, version, body string
		status                      int
	}{
		{http.MethodGet, "/manageable_volumes", "3.17",
			`{"badRequest":{"code":400,"message":"` + required + `"}}`, http.StatusBadRequest},
		{http.MethodGet, "/manageable_snapshots/detail", "3.8",
			`{"badRequest":{"code":400,"message":"Invalid input received: Host field is missing."}}`,
			http.StatusBadRequest},
		{http.MethodGet, "/manageable_volumes?host=zz", "3.17",
			`{"itemNotFound":{"code":404,"message":"Service cinder-volume could not be found on host zz."}}`,
			http.StatusNotFound},
		{http.MethodGet, "/manageable_snapshots?host=zz%23pool", "3.17",
			`{"itemNotFound":{"code":404,"message":"Service cinder-volume could not be found on host zz."}}`,
			http.StatusNotFound},
		{http.MethodGet, "/manageable_volumes?cluster=zz", "3.17",
			`{"itemNotFound":{"code":404,"message":"Service cinder-volume could not be found."}}`,
			http.StatusNotFound},
		{http.MethodGet, "/manageable_volumes?host=zz&sort=name", "3.17",
			`{"badRequest":{"code":400,"message":"Invalid sort keys passed: name"}}`, http.StatusBadRequest},
		{http.MethodGet, "/manageable_volumes?host=sandstack", "3.17",
			`{"manageable-volumes":[{"reference":{"source-name":"volume-` + fixtureVolumeID + `"},` +
				`"size":1,"safe_to_manage":false}]}`, http.StatusOK},
		{http.MethodGet, "/manageable_snapshots/detail?host=sandstack", "3.8",
			`{"manageable-snapshots":[]}`, http.StatusOK},
		{http.MethodGet, "/clusters", "3.7", `{"clusters":[]}`, http.StatusOK},
		{http.MethodGet, "/clusters/detail?is_up=true", "3.44", `{"clusters":[]}`, http.StatusOK},
		{http.MethodGet, "/clusters?bogus=1", "3.44",
			`{"badRequest":{"code":400,"message":"Invalid input received: Invalid filter keys: bogus"}}`,
			http.StatusBadRequest},
		{http.MethodGet, "/clusters/zz", "3.7",
			`{"itemNotFound":{"code":404,"message":"Cluster {'binary': 'cinder-volume', 'name': 'zz'} ` +
				`could not be found."}}`, http.StatusNotFound},
		{http.MethodGet, "/workers/cleanup", "3.24",
			`{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`, http.StatusNotFound},
		{http.MethodDelete, "/workers/zz", "3.24",
			`{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`, http.StatusNotFound},
		{http.MethodPost, "/qos-specs", "3.0",
			`{"badRequest":{"code":400,"message":"An invalid 'name' value was provided. ` +
				`The 'name' can not be None."}}`, http.StatusBadRequest},
	} {
		body := ""
		if test.method == http.MethodPost {
			body = `{"qos_specs":{"name":""}}`
		}
		headers := map[string]string{
			"X-Auth-Token":          f.admin["X-Auth-Token"],
			"OpenStack-API-Version": "volume " + test.version,
		}

		status, _, data := request(t, f.instance, test.method, base+test.path, body, headers)

		require.Equal(t, test.status, status, "%s: %s", test.path, data)
		assert.JSONEq(t, test.body, string(data), test.path)
	}
}
