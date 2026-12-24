package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SHA-256 of repr(valid_description_regex) in UTF-8, computed with CPython 3.14.10 (Unicode 16.0.0)
// from the algorithm in the source below.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/parameter_types.py#L28-L117
const descriptionPatternDigest = "0f71ab9a8b22eba16c7c55281f4f4445185e5b4ac2c1b6c88c8de03e040b854a"

func assertDescriptionPattern(t *testing.T, data []byte, prefix string) {
	t.Helper()
	var fault struct {
		BadRequest struct {
			Message string `json:"message"`
		} `json:"badRequest"`
	}
	require.NoError(t, json.Unmarshal(data, &fault), "%s", data)
	pattern, found := strings.CutPrefix(fault.BadRequest.Message, prefix+" does not match ")
	require.True(t, found, "%s", data)
	digest := sha256.Sum256([]byte(pattern))
	assert.Equal(t, descriptionPatternDigest, hex.EncodeToString(digest[:]), pattern)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/parameter_types.py
func TestVolumeDescriptionsRefuseUnprintableTextWire(t *testing.T) {
	instance := startCompletingServer(t)
	provider := authenticate(t, instance)
	v := volumeWire{t: t, instance: instance, project: volumeProjectID(t, provider), auth: map[string]string{
		"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.71",
	}}
	volumeID := v.createVolume(`{"volume":{"size":1}}`)
	refusals := map[string]string{
		`"a\tb"`:         "Invalid input for field/attribute description. Value: a\tb. 'a\\tb'",
		`"\ud83d\ude00"`: "Invalid input for field/attribute description. Value: \U0001f600. '\U0001f600'",
	}

	for _, test := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/snapshots",
			`{"snapshot":{"volume_id":"` + volumeID + `","description":%s}}`},
		{http.MethodPost, "/types", `{"volume_type":{"name":"typed","description":%s}}`},
		{http.MethodPost, "/group_types", `{"group_type":{"name":"grouped","description":%s}}`},
		{http.MethodPost, "/groups", `{"group":{"group_type":"g","volume_types":["v"],"description":%s}}`},
		{http.MethodPut, "/groups/g", `{"group":{"description":%s}}`},
		{http.MethodPost, "/groups/action",
			`{"create-from-src":{"source_group_id":"` + volumeID + `","description":%s}}`},
		{http.MethodPost, "/group_snapshots",
			`{"group_snapshot":{"group_id":"` + volumeID + `","description":%s}}`},
		{http.MethodPost, "/consistencygroups", `{"consistencygroup":{"volume_types":"v","description":%s}}`},
		{http.MethodPut, "/backups/b", `{"backup":{"description":%s}}`},
		{http.MethodPost, "/os-snapshot-manage",
			`{"snapshot":{"volume_id":"` + volumeID + `","ref":{},"description":%s}}`},
		{http.MethodPost, "/os-volume-manage", `{"volume":{"ref":{},"description":%s}}`},
	} {
		for text, prefix := range refusals {
			status, data := v.call(test.method, test.path, fmt.Sprintf(test.body, text))

			assert.Equal(t, http.StatusBadRequest, status, "%s %s", test.path, data)
			assertDescriptionPattern(t, data, prefix)
		}
		status, data := v.call(test.method, test.path, fmt.Sprintf(test.body, `"line\n"`))

		assert.NotContains(t, string(data), "does not match", "%s %d", test.path, status)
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
