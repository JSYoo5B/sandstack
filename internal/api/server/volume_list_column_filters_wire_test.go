package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2290-L2328
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L447-L510
func TestAdminVolumeColumnAndSubstringFiltersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/volumes"
	named := createdID(t, f.send(t, http.MethodPost, collection,
		`{"volume":{"size":1,"name":"database-01","description":"primary"}}`, f.owner, http.StatusAccepted), "volume")
	list := func(version, query string) []string {
		headers := map[string]string{
			"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume " + version,
		}
		var listed struct {
			Volumes []struct {
				ID string `json:"id"`
			} `json:"volumes"`
		}
		data := f.send(t, http.MethodGet,
			volumePath+"/"+f.adminProject+"/volumes?all_tenants=1&"+query, "", headers, http.StatusOK)
		require.NoError(t, json.Unmarshal(data, &listed))
		ids := []string{}
		for _, volume := range listed.Volumes {
			ids = append(ids, volume.ID)
		}
		return ids
	}

	assert.Equal(t, []string{named}, list("3.31", "name~=base"))
	assert.Equal(t, []string{named}, list("3.31", "description~=prim"))
	assert.Equal(t, []string{named}, list("3.0", "display_name~=base"))
	assert.Equal(t, []string{named}, list("3.0", "id="+named))
	assert.Empty(t, list("3.31", "name~=BASE"))
	assert.Empty(t, list("3.31", "user_id=nobody"))
	assert.Empty(t, list("3.31", "bogus~=x"))
	assert.Len(t, list("3.30", "name~=base"), 2)
	refused := f.send(t, http.MethodGet, collection+"?name~=base", "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.34"},
		http.StatusBadRequest)
	assert.JSONEq(t, cinderBadRequest("Invalid filters name~ are found in query options."), string(refused))
}
