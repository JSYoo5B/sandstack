package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// Glance rejects format assignment in non-queued states even if unchanged.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L197-L221
func TestImageFormatStateChecksPreserveAllMetadataAndPendingFailures(t *testing.T) {
	for _, state := range []string{"active", "uploading", "deactivated"} {
		t.Run(state, func(t *testing.T) {
			seed := domain.Image{
				ID: "image", ProjectID: "owner", Queued: true,
				ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
			}
			service := app.New(seed, time.Now, "", nil)
			if state == "uploading" {
				require.NoError(t, service.Stage(asMember(seed.ProjectID), seed.ID, qcow2Data("staged bytes")))
			} else {
				require.NoError(t, service.Upload(seed.ProjectID, seed.ID, qcow2Data("image bytes")))
				if state == "deactivated" {
					require.NoError(t, service.SetDeactivated(seed.ID, true))
				}
			}
			baseline, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			require.Equal(t, state, baseline.Status())
			require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
			changedName := "must not be stored"
			for _, test := range []struct {
				changes app.ImageUpdate
				want    error
			}{
				{app.ImageUpdate{Name: &changedName, ContainerFormat: &seed.ContainerFormat}, app.ErrContainerFormatImmutable},
				{app.ImageUpdate{Name: &changedName, DiskFormat: &seed.DiskFormat}, app.ErrDiskFormatImmutable},
			} {
				_, err = service.Update(asMember(seed.ProjectID), seed.ID, test.changes)
				assert.ErrorIs(t, err, test.want)
				current, err := service.Get(seed.ProjectID, seed.ID)
				require.NoError(t, err)
				assert.Equal(t, baseline, current)
			}
			_, err = service.GetDetail(asMember(seed.ProjectID), seed.ID)
			assert.ErrorIs(t, err, app.ErrDetailUnavailable)
		})
	}
}

func TestQueuedImageFormatsCanBeSetAndClearedBeforeUpload(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := initial.Add(time.Hour)
	seed := domain.Image{ID: "image", ProjectID: "owner", Queued: true, UpdatedAt: initial}
	service := app.New(seed, func() time.Time { return now }, "", nil)
	bare, qcow2, empty := domain.ContainerFormatBare, domain.DiskFormatQCOW2, ""
	configured, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{
		ContainerFormat: &bare, DiskFormat: &qcow2,
	})
	require.NoError(t, err)
	assert.Equal(t, now, configured.UpdatedAt)
	require.NoError(t, service.CheckUpload(asMember(seed.ProjectID), seed.ID))
	now = now.Add(time.Hour)
	unchanged, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{DiskFormat: &qcow2})
	require.NoError(t, err)
	assert.Equal(t, now, unchanged.UpdatedAt)
	unchanged.UpdatedAt = configured.UpdatedAt
	assert.Equal(t, configured, unchanged)
	cleared, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{DiskFormat: &empty})
	require.NoError(t, err)
	assert.Equal(t, now, cleared.UpdatedAt)
	assert.Empty(t, cleared.DiskFormat)
	assert.Equal(t, bare, cleared.ContainerFormat)
	assert.ErrorIs(t, service.CheckUpload(asMember(seed.ProjectID), seed.ID), app.ErrImageUploadFormats)
	_, err = service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{DiskFormat: &qcow2})
	require.NoError(t, err)
	require.NoError(t, service.Upload(seed.ProjectID, seed.ID, qcow2Data("payload")))
	active, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, "active", active.Status())
}
