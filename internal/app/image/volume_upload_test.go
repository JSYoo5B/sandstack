package image_test

import (
	"crypto/md5"
	"crypto/sha512"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestUploadImageDataHashesVolumeSourceData(t *testing.T) {
	const data = "volume bytes"
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	service := app.New(seed, time.Now, data, func() string { return "00000001-0000-4000-8000-000000000000" })
	queued, err := service.CreateVolumeImage(seed.ProjectID, domain.Image{
		Name: "volume image", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)

	require.NoError(t, service.UploadImageData(seed.ProjectID, queued.ID, seed.ID))
	uploaded, err := service.Get(seed.ProjectID, queued.ID)

	require.NoError(t, err)
	assert.Equal(t, "active", uploaded.Status())
	assert.EqualValues(t, len(data), uploaded.Size)
	assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(data))), uploaded.Checksum)
	assert.Equal(t, "sha512", uploaded.HashAlgo)
	assert.Equal(t, fmt.Sprintf("%x", sha512.Sum512([]byte(data))), uploaded.HashValue)
}
