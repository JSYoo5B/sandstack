package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L598-L609
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L718-L724
func TestVolumeRefusedReadLooksAbsentWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminToken := f.admin["X-Auth-Token"]
	role := createRoleOverWire(t, f.instance, adminToken, `{"role":{"name":"observer"}}`)["id"].(string)
	user := createGrantUser(t, f.instance, adminToken, "volume-policy-observer", "default")
	status, data := keystoneRequest(t, f.instance, adminToken, http.MethodPut,
		"/projects/"+f.project+"/users/"+user+"/roles/"+role, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, f.instance, user, fmt.Sprintf(`{"project":{"id":%q}}`, f.project))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	observer := map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.40"}
	volumes := volumePath + "/" + f.project + "/volumes"
	volume := volumes + "/" + fixtureVolumeID

	for _, test := range []struct{ name, method, path, body string }{
		{"show", http.MethodGet, volume, ""},
		{"update", http.MethodPut, volume, `{"volume":{"name":"renamed"}}`},
		{"delete", http.MethodDelete, volume, ""},
		{"metadata", http.MethodGet, volume + "/metadata", ""},
		{"extend", http.MethodPost, volume + "/action", `{"os-extend":{"new_size":2}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, test.method, test.path, test.body, observer, http.StatusNotFound)

			assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Volume `+fixtureVolumeID+
				` could not be found."}}`, string(body))
		})
	}

	reverted := f.send(t, http.MethodPost, volume+"/action", `{"revert":{"snapshot_id":null}}`, observer,
		http.StatusForbidden)
	cloned := f.send(t, http.MethodPost, volumes, `{"volume":{"source_volid":"`+fixtureVolumeID+`"}}`, observer,
		http.StatusForbidden)

	assertCinderPolicyRefusal(t, reverted, "volume:get")
	assertCinderPolicyRefusal(t, cloned, "volume:get")
}
