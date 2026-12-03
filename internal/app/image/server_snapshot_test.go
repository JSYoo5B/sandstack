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

func TestCompleteSnapshotHashesSourceImageData(t *testing.T) {
	const data = "server disk bytes"
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	service := app.New(seed, time.Now, data, func() string { return "00000001-0000-4000-8000-000000000000" })
	queued, err := service.CreateSnapshot(seed.ProjectID, domain.Image{Name: "snapshot"})
	require.NoError(t, err)

	require.NoError(t, service.CompleteSnapshot(
		seed.ProjectID, queued.ID, seed.ID, domain.ContainerFormatBare, domain.DiskFormatQCOW2, nil,
	))
	snapshot, err := service.Get(seed.ProjectID, queued.ID)

	require.NoError(t, err)
	assert.Equal(t, "active", snapshot.Status())
	assert.EqualValues(t, len(data), snapshot.Size)
	assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(data))), snapshot.Checksum)
	assert.Equal(t, "sha512", snapshot.HashAlgo)
	assert.Equal(t, fmt.Sprintf("%x", sha512.Sum512([]byte(data))), snapshot.HashValue)
}
