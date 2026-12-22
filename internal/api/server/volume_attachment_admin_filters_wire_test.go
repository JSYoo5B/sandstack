package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/attachments.py#L43-L67
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2290-L2328
func TestAdminAttachmentFiltersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	versioned := func(headers map[string]string) map[string]string {
		return map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume 3.34"}
	}
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/attachments",
		fmt.Sprintf(`{"attachment":{"instance_uuid":%q,"volume_uuid":%q}}`, fixtureServerID, fixtureVolumeID),
		versioned(f.owner), http.StatusOK)
	list := func(query string) int {
		var listed struct {
			Attachments []json.RawMessage `json:"attachments"`
		}
		data := f.send(t, http.MethodGet, volumePath+"/"+f.adminProject+"/attachments?"+query, "",
			versioned(f.admin), http.StatusOK)
		require.NoError(t, json.Unmarshal(data, &listed))
		return len(listed.Attachments)
	}

	assert.Zero(t, list(""))
	assert.Equal(t, 1, list("all_tenants=0"))
	assert.Equal(t, 1, list("all_tenants=1&project_id="+f.project))
	assert.Zero(t, list("all_tenants=1&project_id="+f.adminProject))
	assert.Equal(t, 1, list("all_tenants=1&volume_id~="+fixtureVolumeID[:8]))
	assert.Equal(t, 1, list("all_tenants=1&instance_uuid="+fixtureServerID))
	assert.Zero(t, list("all_tenants=1&bogus=1"))
	refused := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/attachments?volume_id~=a", "",
		versioned(f.owner), http.StatusBadRequest)
	assert.JSONEq(t, cinderBadRequest("Invalid filters volume_id~ are found in query options."), string(refused))
}
