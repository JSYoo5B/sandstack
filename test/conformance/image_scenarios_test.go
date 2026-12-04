package conformance

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imagePayload(t *testing.T) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("..", "..", "internal", "api", "server", "fixtures", "blank.qcow2"))
	require.NoError(t, err)
	return payload
}

func imageLifecycle(t *testing.T, env *Env) {
	payload := imagePayload(t)
	client := env.Primary().Image()
	name := env.Name("image")

	created, err := images.Create(env.Ctx(), client, images.CreateOpts{
		Name:            name,
		ContainerFormat: "bare",
		DiskFormat:      "qcow2",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+created.ID, func(ctx context.Context) error {
		return images.Delete(ctx, client, created.ID).ExtractErr()
	})

	assert.Equal(t, images.ImageStatusQueued, created.Status)

	err = imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(payload)).ExtractErr()
	require.NoError(t, err)
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created.ID)
	})
	fetched, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, fetched.Name)
	assert.Equal(t, images.ImageStatusActive, fetched.Status)
	assert.Equal(t, int64(len(payload)), fetched.SizeBytes)

	pages, err := images.List(client, images.ListOpts{Name: name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	err = images.Delete(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
	_, err = images.Get(env.Ctx(), client, created.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func waitForImage(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		image, err := images.Get(ctx, client, id).Extract()
		if err != nil {
			return false, err
		}
		return image.Status == images.ImageStatusActive, nil
	})
}
