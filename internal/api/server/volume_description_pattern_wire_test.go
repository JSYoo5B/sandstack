package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/parameter_types.py
func TestVolumeDescriptionsRefuseUnprintableTextWire(t *testing.T) {
	instance := startCompletingServer(t)
	provider := authenticate(t, instance)
	v := volumeWire{t: t, instance: instance, project: volumeProjectID(t, provider), auth: map[string]string{
		"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.71",
	}}
	volumeID := v.createVolume(`{"volume":{"size":1}}`)

	for _, test := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/snapshots",
			`{"snapshot":{"volume_id":"` + volumeID + `","description":%s}}`},
		{http.MethodPost, "/types", `{"volume_type":{"name":"typed","description":%s}}`},
		{http.MethodPost, "/group_types", `{"group_type":{"name":"grouped","description":%s}}`},
		{http.MethodPost, "/os-snapshot-manage",
			`{"snapshot":{"volume_id":"` + volumeID + `","ref":{},"description":%s}}`},
		{http.MethodPost, "/os-volume-manage", `{"volume":{"ref":{},"description":%s}}`},
	} {
		for _, text := range []string{`"a\tb"`, `"\ud83d\ude00"`} {
			status, data := v.call(test.method, test.path, fmt.Sprintf(test.body, text))

			assert.Equal(t, http.StatusBadRequest, status, "%s %s", test.path, data)
			assert.Contains(t, string(data), "printable character pattern", test.path)
		}
		status, data := v.call(test.method, test.path, fmt.Sprintf(test.body, `"line\n"`))

		assert.NotContains(t, string(data), "printable character pattern", "%s %d", test.path, status)
	}
	snapshotID := v.createSnapshot(volumeID)
	for _, field := range []string{"description", "display_description"} {
		for text, expected := range map[string]int{
			`"a\tb"`: http.StatusBadRequest, `"\ud83d\ude00"`: http.StatusBadRequest, `"line\n"`: http.StatusOK,
		} {
			status, data := v.call(http.MethodPut, "/snapshots/"+snapshotID, `{"snapshot":{"`+field+`":`+text+`}}`)

			assert.Equal(t, expected, status, "%s %s %s", field, text, data)
		}
	}
}
