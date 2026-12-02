package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Extension outcomes are SandStack controls. ADRs 0008 and 0009 require
// deterministic effects verified through the real SDK resource baseline.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedExtensionCompletionControlPreservesOutcomes(t *testing.T) {
	for _, failed := range []bool{false, true} {
		action, target := "complete-extend", "available"
		if failed {
			action, target = "fail-extend", "error_extending"
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			created, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{
				Name: "encoded extension", Description: "preserved", Size: 2,
				Metadata: map[string]string{"saved": "value"},
			}, nil).Extract()
			require.NoError(t, err)
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			available, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "available", available.Status)
			newSize := available.Size + 2
			require.NoError(t, volumes.ExtendSize(ctx, clients.volume, created.ID,
				volumes.ExtendSizeOpts{NewSize: newSize}).ExtractErr())
			pending, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			wantPending := *available
			wantPending.Status, wantPending.UpdatedAt = "extending", pending.UpdatedAt
			assert.Equal(t, &wantPending, pending)
			require.Equal(t, available.Size, pending.Size)
			prefix := "/_sandstack/volume/volumes/" + strings.Replace(created.ID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, clients.volume.ProviderClient.Token(), func() {
				read, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pending, read)
			})

			status, _, body = request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			finished, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			want := *pending
			want.Status, want.UpdatedAt = target, finished.UpdatedAt
			if !failed {
				want.Size = newSize
			}
			assert.False(t, finished.UpdatedAt.Before(pending.UpdatedAt))
			assert.Equal(t, &want, finished)
			for _, repeated := range []string{"complete-extend", "fail-extend"} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeated, "", admin)
				require.Equal(t, http.StatusConflict, status, "%s", body)
				assert.Equal(t, "The volume has no pending extension\n", string(body))
				read, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finished, read)
			}
		})
	}
}
