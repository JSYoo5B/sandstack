package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2345-L2374
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3147-L3150
func TestVolumeSequenceFiltersWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	small := wire.volume(t, `{"volume":{"size":1,"name":"small"}}`)
	large := wire.volume(t, `{"volume":{"size":7,"name":"large"}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(small))
	list := func(admin bool, key, value string) []string {
		t.Helper()
		path := "/volumes?sort=size:asc&" + key + "=" + url.QueryEscape(value)
		send := wire.member
		if admin {
			path += "&all_tenants=1&project_id=" + wire.f.project
			send = wire.admin
		}
		var listed struct {
			Volumes []struct {
				ID string `json:"id"`
			} `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(send(t, http.MethodGet, path, "", http.StatusOK), &listed))
		var ids []string
		for _, volume := range listed.Volumes {
			if volume.ID == small || volume.ID == large {
				ids = append(ids, volume.ID)
			}
		}
		return ids
	}

	both := []string{small, large}
	for _, test := range []struct {
		key   string
		value string
		want  []string
	}{
		{"availability_zone", `['nova', 'other']`, both},
		{"availability_zone", `('nova',)`, both},
		{"availability_zone", `('nova')`, both},
		{"availability_zone", `{'nova'}`, both},
		{"availability_zone", `'other', "nova"`, both},
		{"availability_zone", `['other', None]`, nil},
		{"availability_zone", `[]`, nil},
		{"availability_zone", `{}`, nil},
		{"availability_zone", `{'nova': 1}`, nil},
		{"availability_zone", `[['nova']]`, nil},
		{"availability_zone", `[nova]`, nil},
		{"availability_zone", `['nova'`, nil},
		{"status", `['available']`, []string{small}},
		{"status", `['available','creating',]`, both},
		{"size", `(7, 9)`, []string{large}},
		{"migration_status", `['success']`, nil},
	} {
		assert.Equal(t, test.want, list(false, test.key, test.value), "%s=%s", test.key, test.value)
	}
	assert.Equal(t, []string{large}, list(true, "id", `['`+large+`']`))
	assert.Equal(t, both, list(true, "id~", `['`+large+`']`))
}
