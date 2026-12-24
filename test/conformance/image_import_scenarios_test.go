package conformance

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imageImport(t *testing.T, env *Env) {
	client := env.Primary().Image()
	ctx := env.Ctx()
	payload := imagePayload(t)

	info, err := imageimport.Get(ctx, client).Extract()
	require.NoError(t, err)

	require.Contains(t, info.ImportMethods.Value, string(imageimport.GlanceDirectMethod))

	created := createImage(t, env, client, env.Name("imported"), nil)
	directImport := imageimport.CreateOpts{Name: imageimport.GlanceDirectMethod}

	assertStatusCode(t, imageimport.Create(ctx, client, created.ID, directImport).ExtractErr(), http.StatusConflict)

	require.NoError(t, imagedata.Stage(ctx, client, created.ID, bytes.NewReader(payload)).ExtractErr())
	staged, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatus("uploading"), staged.Status)
	assertStatusCode(t,
		imagedata.Stage(ctx, client, created.ID, bytes.NewReader(payload)).ExtractErr(), http.StatusConflict)

	require.NoError(t, imageimport.Create(ctx, client, created.ID, directImport).ExtractErr())
	env.Poll("imported image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created.ID)
	})
	reader, err := imagedata.Download(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	downloaded, err := io.ReadAll(reader)
	require.NoError(t, reader.Close())
	require.NoError(t, err)

	assert.Equal(t, payload, downloaded)
}

func imageHidden(t *testing.T, env *Env) {
	client := env.Primary().Image()
	ctx := env.Ctx()
	name := env.Name("hidden")
	created := createImage(t, env, client, name, nil)

	assert.False(t, created.Hidden)

	for _, hidden := range []bool{true, false} {
		updated, err := images.Update(ctx, client, created.ID, images.UpdateOpts{
			images.ReplaceImageHidden{NewHidden: hidden},
		}).Extract()
		require.NoError(t, err)

		assert.Equal(t, hidden, updated.Hidden)

		for _, filter := range []bool{true, false} {
			listed := listImages(t, env, client, images.ListOpts{Name: name, Hidden: filter})

			if hidden == filter {
				assert.Equal(t, []string{created.ID}, imageIDs(listed))
			} else {
				assert.Empty(t, listed)
			}
		}
		require.NoError(t, images.Get(ctx, client, created.ID).Err)
	}
}
