package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py
func TestCinderVolumeViewByRoleAndVersionWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := createdID(t, wire.f.send(t, http.MethodPost, volumePath+"/"+wire.f.project+"/volumes",
		`{"volume":{"size":1}}`, wire.f.owner, http.StatusAccepted), "volume")
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	wire.member(t, http.MethodPost, "/volumes/"+volume+"/action",
		`{"os-attach":{"host_name":"node-1","mountpoint":"/dev/vdb"}}`, http.StatusAccepted)
	show := func(data []byte) map[string]any {
		var body map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &body))
		return body["volume"]
	}
	hostName := func(view map[string]any) any {
		attachments, ok := view["attachments"].([]any)
		require.True(t, ok)
		require.Len(t, attachments, 1)
		return attachments[0].(map[string]any)["host_name"]
	}

	owned := show(wire.member(t, http.MethodGet, "/volumes/"+volume, "", http.StatusOK))
	administered := show(wire.admin(t, http.MethodGet, "/volumes/"+volume, "", http.StatusOK))
	early := show(wire.f.send(t, http.MethodGet, volumePath+"/"+wire.f.adminProject+"/volumes/"+volume, "",
		wire.f.admin, http.StatusOK))

	assert.Nil(t, hostName(owned))
	assert.Equal(t, "node-1", hostName(administered))
	assert.NotContains(t, owned, "migration_status")
	assert.NotContains(t, owned, "provider_id")
	assert.Contains(t, administered, "migration_status")
	assert.Contains(t, administered, "provider_id")
	assert.Contains(t, early, "migration_status")
	assert.NotContains(t, early, "provider_id")
}
