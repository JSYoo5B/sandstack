package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Volume completion is a SandStack control. ADRs 0008 and 0009 require
// deterministic effects verified through the same real SDK resource view.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedVolumeCreationControlPreservesLifecycle(t *testing.T) {
	instance := startServer(t, "")
	clients, ctx := newBootClients(t, instance), t.Context()
	created, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{
		Name: "encoded completion", Size: 2, Metadata: map[string]string{"saved": "value"},
	}, nil).Extract()
	require.NoError(t, err)
	creating, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, "creating", creating.Status)
	path := "/_sandstack/volume/volumes/" + strings.Replace(created.ID, "-", "%2D", 1) + "/complete-create"
	assertCompletionControlGuards(t, instance, path, clients.volume.ProviderClient.Token(), func() {
		read, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, creating, read)
	})
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}

	status, _, body := request(t, instance, http.MethodPut, path, "", admin)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	available, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
	require.NoError(t, err)
	want := *creating
	want.Status, want.UpdatedAt = "available", available.UpdatedAt
	assert.False(t, available.UpdatedAt.Before(creating.UpdatedAt))
	assert.Equal(t, &want, available)
	status, _, body = request(t, instance, http.MethodPut, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	retained, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, available, retained)
}

// The fault setter is a SandStack control, including its 409 state guard.
func TestEscapedVolumeFaultControlPreservesTransitionsAndConflicts(t *testing.T) {
	for _, action := range []string{"set", "clear"} {
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			canonical := "/_sandstack/volume/volumes/" + fixtureVolumeID
			encoded := "/_sandstack/volume/volumes/" + strings.Replace(fixtureVolumeID, "-", "%2D", 1)
			doubled := "/_sandstack/volume/volumes/" + strings.Replace(fixtureVolumeID, "-", "%252D", 1)
			read := func() *volumes.Volume {
				t.Helper()
				volume, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
				require.NoError(t, err)
				return volume
			}
			original := read()
			require.Equal(t, "available", original.Status)
			method, target := http.MethodPut, "error"
			if action == "clear" {
				status, _, body := request(t, instance, http.MethodPut, canonical+"/fault", "", admin)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				method, target = http.MethodDelete, "available"
			}
			baseline := read()
			for _, deniedMethod := range []string{http.MethodPut, http.MethodDelete} {
				for _, invalid := range []string{"missing", "wrong", "duplicate"} {
					req, err := http.NewRequestWithContext(ctx, deniedMethod, instance.URL+encoded+"/fault", nil)
					require.NoError(t, err)
					switch invalid {
					case "wrong":
						req.Header.Set("X-SandStack-Admin-Token", clients.volume.ProviderClient.Token())
					case "duplicate":
						req.Header.Add("X-SandStack-Admin-Token", adminToken)
						req.Header.Add("X-SandStack-Admin-Token", adminToken)
					}
					response, err := instance.Client().Do(req)
					require.NoError(t, err)
					body, readErr := io.ReadAll(response.Body)
					closeErr := response.Body.Close()
					require.NoError(t, readErr)
					require.NoError(t, closeErr)
					require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", body)
					assert.Equal(t, baseline, read())
				}
				status, _, body := request(t, instance, deniedMethod, doubled+"/fault", "", admin)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assert.Equal(t, baseline, read())
			}

			status, _, body := request(t, instance, method, encoded+"/fault", "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			changed := read()
			want := *baseline
			want.Status, want.UpdatedAt = target, changed.UpdatedAt
			assert.False(t, changed.UpdatedAt.Before(baseline.UpdatedAt))
			assert.Equal(t, &want, changed)
			status, _, body = request(t, instance, method, encoded+"/fault", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Equal(t, changed, read())
			if action == "clear" {
				return
			}
			status, _, body = request(t, instance, http.MethodPut, encoded+"/complete-create", "", admin)
			require.Equal(t, http.StatusConflict, status, "%s", body)
			assert.Equal(t, "Volume creation cannot be completed in its current state\n", string(body))
			assert.Equal(t, changed, read())
			status, _, body = request(t, instance, http.MethodDelete, encoded+"/fault", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			available := read()
			want.Status, want.UpdatedAt = "available", available.UpdatedAt
			assert.Equal(t, &want, available)
			status, _, body = request(t, instance, http.MethodDelete, encoded+"/fault", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Equal(t, available, read())
			require.NoError(t, volumes.ExtendSize(ctx, clients.volume, fixtureVolumeID,
				volumes.ExtendSizeOpts{NewSize: available.Size + 1}).ExtractErr())
			pending := read()
			require.Equal(t, "extending", pending.Status)

			status, _, body = request(t, instance, http.MethodPut, encoded+"/fault", "", admin)

			require.Equal(t, http.StatusConflict, status, "%s", body)
			assert.Equal(t, "Volume fault cannot be changed in its current state\n", string(body))
			assert.Equal(t, pending, read())
			status, _, body = request(t, instance, http.MethodPut, canonical+"/complete-extend", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			completed := read()
			want = *pending
			want.Status, want.Size, want.UpdatedAt = "available", available.Size+1, completed.UpdatedAt
			assert.Equal(t, &want, completed)
		})
	}
}
