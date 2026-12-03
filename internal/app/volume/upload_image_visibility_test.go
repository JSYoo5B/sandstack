package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L243-L252
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1534-L1549
func TestUploadImagePassesVisibilityAndProtectionToImage(t *testing.T) {
	fixture := newUploadFixture(t)

	uploaded, err := fixture.volumes.UploadImage(fixture.seed.ProjectID, fixture.seed.ID, app.UploadImageRequest{
		ImageName: "community upload", ContainerFormat: "bare", DiskFormat: "raw",
		Visibility: imagedomain.VisibilityCommunity, Protected: true,
	})

	require.NoError(t, err)
	assert.Equal(t, imagedomain.VisibilityCommunity, uploaded.Image.Visibility)
	assert.True(t, uploaded.Image.Protected)
	image, err := fixture.images.Get(fixture.seed.ProjectID, uploaded.Image.ID)
	require.NoError(t, err)
	assert.Equal(t, "active", image.Status())
	assert.Equal(t, imagedomain.VisibilityCommunity, image.Visibility)
	assert.True(t, image.Protected)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L243-L252
func TestUploadImageWithoutVisibilityKeepsImageServiceDefault(t *testing.T) {
	fixture := newUploadFixture(t)

	uploaded, err := fixture.volumes.UploadImage(fixture.seed.ProjectID, fixture.seed.ID, app.UploadImageRequest{
		ImageName: "default upload", ContainerFormat: "bare", DiskFormat: "raw",
	})

	require.NoError(t, err)
	assert.Equal(t, imagedomain.VisibilityShared, uploaded.Image.Visibility)
	assert.False(t, uploaded.Image.Protected)
}
