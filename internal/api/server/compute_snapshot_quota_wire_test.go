package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3640-L3761
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L354-L368
func TestNovaCreateImageRefusesVolumeSnapshotsOverQuotaWire(t *testing.T) {
	tests := []struct {
		name  string
		quota func(used, root int) string
		taken int
	}{
		{name: "snapshot count for every volume", quota: func(int, int) string { return `{"snapshots":1}` }},
		{name: "gigabytes after the first volume", quota: func(used, root int) string {
			return fmt.Sprintf(`{"gigabytes":%d}`, used+root)
		}, taken: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := bootVolumeBackedServer(t)
			admin := issueAdminToken(t, server.instance, "")
			root := server.volume(t, server.rootID)
			quotaPath := "/volume/v3/" + admin.Project.ID + "/os-quota-sets/" + root.TenantID
			auth := map[string]string{"X-Auth-Token": admin.ID}
			status, _, body := request(t, server.instance, http.MethodGet, quotaPath+"?usage=true", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var usage struct {
				QuotaSet struct {
					Gigabytes struct {
						InUse int `json:"in_use"`
					} `json:"gigabytes"`
				} `json:"quota_set"`
			}
			require.NoError(t, json.Unmarshal(body, &usage))
			status, _, body = request(t, server.instance, http.MethodPut, quotaPath,
				`{"quota_set":`+test.quota(usage.QuotaSet.Gigabytes.InUse, root.Size)+`}`, auth)
			require.Equal(t, http.StatusOK, status, "%s", body)

			status, _, body = computeVersionCall(t, server.instance, server.token, "2.45", http.MethodPost,
				"/servers/"+server.id+"/action", `{"createImage":{"name":"db-snap"}}`)

			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Quota exceeded for resources: snapshots"}}`,
				string(body))
			pages, err := snapshots.List(server.clients.volume, snapshots.ListOpts{}).AllPages(t.Context())
			require.NoError(t, err)
			taken, err := snapshots.ExtractSnapshots(pages)
			require.NoError(t, err)
			assert.Len(t, taken, test.taken)
		})
	}
}
