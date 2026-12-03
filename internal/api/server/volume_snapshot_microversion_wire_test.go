package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/snapshots.py#L23-L37
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/views/snapshots.py#L27-L60
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L57-L65
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L122-L181
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L185-L260
func TestSnapshotGroupAndUserFieldsByMicroversionWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)
	base := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots"

	for _, test := range []struct {
		header   string
		response string
		group    bool
		user     bool
	}{
		{header: "", response: "volume 3.0"},
		{header: "volume 3.13", response: "volume 3.13"},
		{header: "volume 3.14", response: "volume 3.14", group: true},
		{header: "volume 3.40", response: "volume 3.40", group: true},
		{header: "volume 3.41", response: "volume 3.41", group: true, user: true},
		{header: "volume latest", response: "volume 3.44", group: true, user: true},
	} {
		t.Run(test.response, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.header != "" {
				headers["OpenStack-API-Version"] = test.header
			}
			send := func(method, path, body string, status int) map[string]any {
				t.Helper()
				code, responseHeaders, data := request(t, instance, method, path, body, headers)
				require.Equal(t, status, code, "%s", data)
				requireJSON(t, responseHeaders)
				require.Equal(t, test.response, responseHeaders.Get("OpenStack-API-Version"))
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				return decoded
			}
			assertVersionFields := func(snapshot any) {
				t.Helper()
				fields, ok := snapshot.(map[string]any)
				require.True(t, ok, "%v", snapshot)
				group, hasGroup := fields["group_snapshot_id"]
				assert.Equal(t, test.group, hasGroup, "%v", fields)
				if hasGroup {
					assert.Nil(t, group)
				}
				user, hasUser := fields["user_id"]
				assert.Equal(t, test.user, hasUser, "%v", fields)
				if hasUser {
					assert.Equal(t, userID, user)
				}
			}

			created := send(http.MethodPost, base,
				`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","name":"versioned"}}`, http.StatusAccepted)
			snapshot, ok := created["snapshot"].(map[string]any)
			require.True(t, ok, "%v", created)
			id, ok := snapshot["id"].(string)
			require.True(t, ok)
			shown := send(http.MethodGet, base+"/"+id, "", http.StatusOK)
			updated := send(http.MethodPut, base+"/"+id, `{"snapshot":{"name":"renamed"}}`, http.StatusOK)
			detailed := send(http.MethodGet, base+"/detail", "", http.StatusOK)
			summaries := send(http.MethodGet, base, "", http.StatusOK)

			assertVersionFields(created["snapshot"])
			assert.NotContains(t, snapshot, "os-extended-snapshot-attributes:project_id")
			assertVersionFields(shown["snapshot"])
			assertVersionFields(updated["snapshot"])
			detailItems, ok := detailed["snapshots"].([]any)
			require.True(t, ok)
			require.NotEmpty(t, detailItems)
			for _, item := range detailItems {
				assertVersionFields(item)
			}
			summaryItems, ok := summaries["snapshots"].([]any)
			require.True(t, ok)
			require.NotEmpty(t, summaryItems)
			for _, item := range summaryItems {
				fields, ok := item.(map[string]any)
				require.True(t, ok)
				assert.NotContains(t, fields, "group_snapshot_id")
				assert.NotContains(t, fields, "user_id")
			}
		})
	}
}
