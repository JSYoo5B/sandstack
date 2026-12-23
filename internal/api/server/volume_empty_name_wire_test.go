package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L378-L388
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L195-L215
func TestCinderKeepsEmptyNamesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project

	for _, test := range []struct {
		name, path, key, body, wantName, wantDescription string
	}{
		{"volume empty", "/volumes", "volume", `{"volume":{"size":1,"name":"","description":""}}`, `""`, `""`},
		{"volume blank", "/volumes", "volume", `{"volume":{"size":1,"name":"   "}}`, `""`, `null`},
		{"volume alias", "/volumes", "volume", `{"volume":{"size":1,"display_name":""}}`, `""`, `null`},
		{"volume null wins over alias", "/volumes", "volume",
			`{"volume":{"size":1,"name":null,"display_name":"x"}}`, `null`, `null`},
		{"volume omitted", "/volumes", "volume", `{"volume":{"size":1}}`, `null`, `null`},
		{"snapshot empty", "/snapshots", "snapshot",
			`{"snapshot":{"volume_id":"` + fixtureVolumeID + `","name":"","description":" "}}`, `""`, `""`},
		{"snapshot omitted", "/snapshots", "snapshot",
			`{"snapshot":{"volume_id":"` + fixtureVolumeID + `"}}`, `null`, `null`},
	} {
		created := f.send(t, http.MethodPost, base+test.path, test.body, f.owner, http.StatusAccepted)

		shown := f.send(t, http.MethodGet, base+test.path+"/"+createdID(t, created, test.key), "", f.owner,
			http.StatusOK)

		var body map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(shown, &body))
		assert.Equal(t, test.wantName, string(body[test.key]["name"]), test.name)
		assert.Equal(t, test.wantDescription, string(body[test.key]["description"]), test.name)
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L88-L100
func TestGophercloudTransferNameIsTrimmed(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)

	transfer, err := transfers.Create(t.Context(), storage, transfers.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "  moved  ",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, "moved", transfer.Name)
}
