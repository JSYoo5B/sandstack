package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L699-L742
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3036-L3178
func TestAdminVolumePlacementFiltersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/volumes"
	f.send(t, http.MethodPost, base, `{"volume":{"size":1}}`, f.admin, http.StatusAccepted)
	var listed struct {
		Volumes []struct {
			Host string `json:"os-vol-host-attr:host"`
		} `json:"volumes"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, base+"/detail", "", f.admin, http.StatusOK), &listed))
	require.Len(t, listed.Volumes, 1)
	pool := listed.Volumes[0].Host
	require.Contains(t, pool, "@")
	require.Contains(t, pool, "#")
	host, backend := pool[:strings.Index(pool, "@")], pool[:strings.Index(pool, "#")]

	for _, test := range []struct {
		query url.Values
		want  int
	}{
		{url.Values{"host": {pool}}, 1},
		{url.Values{"host": {backend}}, 1},
		{url.Values{"host": {host}}, 1},
		{url.Values{"host": {"elsewhere"}}, 0},
		{url.Values{"host": {""}}, 1},
		{url.Values{"host": {"None"}}, 1},
		{url.Values{"host": {host, pool}}, 1},
		{url.Values{"host": {pool, host}}, 0},
		{url.Values{"host": {host, "elsewhere", pool}}, 1},
		{url.Values{"host~": {backend[1:]}}, 1},
		{url.Values{"cluster_name": {"any"}}, 0},
		{url.Values{"cluster_name": {""}}, 1},
		{url.Values{"availability_zone": {"elsewhere", "nova"}}, 1},
		{url.Values{"availability_zone": {"nova", "elsewhere"}}, 0},
	} {
		data := f.send(t, http.MethodGet, base+"?"+test.query.Encode(), "", f.admin, http.StatusOK)

		require.NoError(t, json.Unmarshal(data, &listed))
		assert.Len(t, listed.Volumes, test.want, test.query.Encode())
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L97-L120
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4452-L4500
func TestVolumeTypeUnreadableExtraSpecsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	const fault = `{"computeFault":{"code":500,` +
		`"message":"The server has either erred or is incapable of performing the requested operation."}}`

	for _, test := range []struct {
		value, version string
		admin          bool
		want           int
	}{
		{"{}", "3.0", true, http.StatusInternalServerError},
		{"abc", "3.0", true, http.StatusInternalServerError},
		{"[]", "3.52", true, http.StatusInternalServerError},
		{"{}", "3.52", false, http.StatusInternalServerError},
		{"abc", "3.52", false, http.StatusInternalServerError},
		{"{}", "3.51", false, http.StatusOK},
		{"{'multiattach': 1}", "3.52", true, http.StatusOK},
	} {
		headers := map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"]}
		project := f.project
		if test.admin {
			headers["X-Auth-Token"], project = f.admin["X-Auth-Token"], f.adminProject
		}
		headers["OpenStack-API-Version"] = "volume " + test.version
		path := volumePath + "/" + project + "/types?extra_specs=" + url.QueryEscape(test.value)

		status, _, data := request(t, f.instance, http.MethodGet, path, "", headers)

		require.Equal(t, test.want, status, "%s %s: %s", test.version, test.value, data)
		if status != http.StatusOK {
			assert.JSONEq(t, fault, string(data))
		}
	}
}
