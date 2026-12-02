package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertCompletionControlGuards(
	t *testing.T, instance *httptest.Server, path, userToken string, assertPending func(),
) {
	t.Helper()
	for _, invalid := range []string{"missing", "wrong", "duplicate"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, instance.URL+path, nil)
		require.NoError(t, err)
		switch invalid {
		case "wrong":
			req.Header.Set("X-SandStack-Admin-Token", userToken)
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
		assertPending()
	}
	doubled := strings.Replace(path, "%2D", "%252D", 1)
	status, _, body := request(t, instance, http.MethodPut, doubled, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	assertPending()
}

// These completion URLs are SandStack controls. ADRs 0008 and 0009 require
// deterministic transitions observed through the same real client baseline.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedBuildCompletionControlPreservesOutcomes(t *testing.T) {
	rootTest := t
	for _, failed := range []bool{false, true} {
		action, opposite := "complete-create", "fail-create"
		if failed {
			action, opposite = opposite, action
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			prepareBootNetwork(t, clients.network)
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			hold := "/_sandstack/compute/hold-builds"
			status, _, body := request(t, instance, http.MethodPut, hold, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			t.Cleanup(func() {
				status, _, body := request(rootTest, instance, http.MethodDelete, hold, "", admin)
				assert.Equal(t, http.StatusNoContent, status, "%s", body)
			})
			created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
				Name: "encoded held build", ImageRef: fixtureImageID, FlavorRef: "1",
			}, nil).Extract()
			require.NoError(t, err)
			pending, err := servers.Get(ctx, clients.compute, created.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "BUILD", pending.Status)
			require.Equal(t, "scheduling", pending.TaskState)
			prefix := "/_sandstack/compute/servers/" + strings.Replace(created.ID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, clients.compute.ProviderClient.Token(), func() {
				read, err := servers.Get(ctx, clients.compute, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pending, read)
			})

			status, _, body = request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			finished, err := servers.Get(ctx, clients.compute, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, pending.ID, finished.ID)
			assert.Equal(t, pending.Name, finished.Name)
			assert.Equal(t, pending.Created, finished.Created)
			assert.Empty(t, finished.TaskState)
			if failed {
				assert.Equal(t, "ERROR", finished.Status)
				assert.Equal(t, 500, finished.Fault.Code)
				assert.Equal(t, "No valid host was found. There are not enough hosts available.", finished.Fault.Message)
			} else {
				assert.Equal(t, "ACTIVE", finished.Status)
				assert.Zero(t, finished.Fault.Code)
			}
			for _, repeat := range []struct {
				action string
				status int
			}{
				{action, http.StatusNoContent}, {opposite, http.StatusConflict},
			} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeat.action, "", admin)
				require.Equal(t, repeat.status, status, "%s", body)
				retained, err := servers.Get(ctx, clients.compute, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finished, retained)
			}
		})
	}
}

func TestEscapedImageCompletionControlPreservesOutcomes(t *testing.T) {
	rootTest := t
	for _, failed := range []bool{false, true} {
		action := "complete-image"
		if failed {
			action = "fail-image"
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			provider := authenticate(t, instance)
			clients, ctx := newBootClients(t, instance), t.Context()
			imageClient := imageClients(t, provider)[0]
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			hold := "/_sandstack/compute/hold-images"
			status, _, body := request(t, instance, http.MethodPut, hold, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			t.Cleanup(func() {
				status, _, body := request(rootTest, instance, http.MethodDelete, hold, "", admin)
				assert.Equal(t, http.StatusNoContent, status, "%s", body)
			})
			imageID, err := servers.CreateImage(ctx, clients.compute, fixtureServerID,
				servers.CreateImageOpts{Name: "encoded held image"}).ExtractImageID()
			require.NoError(t, err)
			pending, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
			require.NoError(t, err)
			require.Equal(t, "image_snapshot_pending", pending.TaskState)
			queued, err := images.Get(ctx, imageClient, imageID).Extract()
			require.NoError(t, err)
			require.Equal(t, images.ImageStatusQueued, queued.Status)
			prefix := "/_sandstack/compute/servers/" + strings.Replace(fixtureServerID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, provider.Token(), func() {
				read, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pending, read)
				image, err := images.Get(ctx, imageClient, imageID).Extract()
				require.NoError(t, err)
				assert.Equal(t, queued, image)
			})

			status, _, body = request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			finished, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
			require.NoError(t, err)
			want := *pending
			want.TaskState, want.Updated = "", finished.Updated
			assert.Equal(t, &want, finished)
			var completed *images.Image
			if failed {
				_, err := images.Get(ctx, imageClient, imageID).Extract()
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
			} else {
				completed, err = images.Get(ctx, imageClient, imageID).Extract()
				require.NoError(t, err)
				assert.Equal(t, queued.ID, completed.ID)
				assert.Equal(t, queued.Name, completed.Name)
				assert.Equal(t, images.ImageStatusActive, completed.Status)
				assert.Equal(t, fixtureImageMD5, completed.Checksum)
				assert.EqualValues(t, fixtureImageDataSize, completed.SizeBytes)
			}
			for _, repeat := range []string{"complete-image", "fail-image"} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeat, "", admin)
				require.Equal(t, http.StatusConflict, status, "%s", body)
				read, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finished, read)
				image, err := images.Get(ctx, imageClient, imageID).Extract()
				if failed {
					assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
				} else {
					require.NoError(t, err)
					assert.Equal(t, completed, image)
				}
			}
		})
	}
}
