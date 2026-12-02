package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Snapshot completion and transient detail failures are SandStack controls.
// ADRs 0008 and 0009 require deterministic effects through real SDK baselines.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedSnapshotCompletionControlPreservesOutcomes(t *testing.T) {
	for _, failed := range []bool{false, true} {
		action, opposite, target := "complete-create", "fail-create", "available"
		if failed {
			action, opposite, target = opposite, action, "error"
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			created, err := snapshots.Create(ctx, clients.volume, snapshots.CreateOpts{
				VolumeID: fixtureVolumeID, Name: "encoded snapshot completion", Description: "preserved",
				Metadata: map[string]string{"saved": "value"},
			}).Extract()
			require.NoError(t, err)
			pending, err := snapshots.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "creating", pending.Status)
			require.Equal(t, "0%", pending.Progress)
			source, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
			require.NoError(t, err)
			assertSourceUnchanged := func() {
				t.Helper()
				read, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
				require.NoError(t, err)
				assert.Equal(t, source, read)
			}
			prefix := "/_sandstack/volume/snapshots/" + strings.Replace(created.ID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, clients.volume.ProviderClient.Token(), func() {
				read, err := snapshots.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pending, read)
				assertSourceUnchanged()
			})
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			status, _, body := request(t, instance, http.MethodPut,
				snapshotControlPath(created.ID, "unavailable-detail"), "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)

			status, _, body = request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			_, err = snapshots.Get(ctx, clients.volume, created.ID).Extract()
			require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
			finished, err := snapshots.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			want := *pending
			want.Status, want.UpdatedAt = target, finished.UpdatedAt
			if !failed {
				want.Progress = "100%"
			}
			assert.False(t, finished.UpdatedAt.Before(pending.UpdatedAt))
			assert.Equal(t, &want, finished)
			assertSourceUnchanged()
			for _, repeated := range []struct {
				action string
				status int
			}{
				{action, http.StatusNoContent}, {opposite, http.StatusConflict},
			} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeated.action, "", admin)
				require.Equal(t, repeated.status, status, "%s", body)
				read, err := snapshots.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finished, read)
				assertSourceUnchanged()
			}
		})
	}
}
