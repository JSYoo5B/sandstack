package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVolumeRepeatedKeysKeepLastValueWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	collection := project + "/volumes/" + fixtureVolumeID + "/metadata"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"}

	for _, test := range []struct {
		method, path, body, expected string
	}{
		{http.MethodPut, collection, `{"metadata":{"first":"1"},"metadata":{"stage":"a","stage":"b"}}`,
			`{"metadata":{"stage":"b"}}`},
		{http.MethodPost, collection, `{"metadata":{"stage":"c","stage":"d"}}`,
			`{"metadata":{"stage":"d"}}`},
		{http.MethodPut, collection + "/stage", `{"meta":{"stage":"e","stage":"f"}}`,
			`{"meta":{"stage":"f"}}`},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, auth)

		require.Equal(t, http.StatusOK, status, "%s: %s", test.body, body)
		assert.JSONEq(t, test.expected, string(body))
	}

	status, _, body := request(t, instance, http.MethodPost, project+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-set_bootable":{"bootable":true},"os-set_bootable":{"bootable":false,"bootable":true}}`, auth)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
