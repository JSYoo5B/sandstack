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

func TestGlanceDirectImportActivatesStagedPayload(t *testing.T) {
	const id = "00000001-0000-4000-8000-000000000000"
	payload := qcow2Data("staged bytes")
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "seed bytes", func() string { return id })
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "import", Visibility: domain.VisibilityCommunity,
		ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	assert.ErrorIs(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}), app.ErrImportNotStaged)

	now = now.Add(time.Minute)
	assert.ErrorIs(t, service.Stage(asMember("foreign"), queued.ID, "discard me"), app.ErrImageForbidden)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, payload))
	staged, err := service.Get(seed.ProjectID, queued.ID)
	require.NoError(t, err)

	assert.Equal(t, "uploading", staged.Status())
	assert.EqualValues(t, len(payload), staged.Size)
	assert.Empty(t, staged.Checksum)
	assert.Equal(t, now, staged.UpdatedAt)
	var transition *app.StatusTransitionError
	require.ErrorAs(t, service.Stage(asMember(seed.ProjectID), queued.ID, payload), &transition)
	assert.Equal(t, "Image status transition from uploading to uploading is not allowed", transition.Error())
	assert.ErrorIs(t, service.Import(asMember("foreign"), queued.ID, app.ImportCaller{}), app.ErrImageForbidden)
	assert.ErrorIs(t, service.Upload(seed.ProjectID, queued.ID, payload), app.ErrImageUploadState)

	now = now.Add(time.Minute)
	require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}))
	active, err := service.Get(seed.ProjectID, queued.ID)
	require.NoError(t, err)
	data, checksum, err := service.Download("foreign", queued.ID)
	require.NoError(t, err)

	assert.Equal(t, "active", active.Status())
	assert.EqualValues(t, len(payload), active.Size)
	assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(payload))), active.Checksum)
	assert.Equal(t, "sha512", active.HashAlgo)
	assert.Equal(t, fmt.Sprintf("%x", sha512.Sum512([]byte(payload))), active.HashValue)
	assert.Equal(t, map[string]string{
		"os_glance_importing_to_stores": "",
		"os_glance_failed_import":       "",
	}, active.Properties)
	assert.Equal(t, now, active.UpdatedAt)
	assert.Equal(t, payload, data)
	assert.Equal(t, active.Checksum, checksum)
	assert.ErrorIs(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}), app.ErrImportActive)
	require.ErrorAs(t, service.Stage(asMember(seed.ProjectID), queued.ID, payload), &transition)
	assert.Equal(t, "active", transition.From)
}

func TestGlanceDirectImportRequiresFormats(t *testing.T) {
	const id = "00000001-0000-4000-8000-000000000000"
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", func() string { return id })
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "no formats"})
	require.NoError(t, err)

	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, "bytes"))
	err = service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{})

	assert.ErrorIs(t, err, app.ErrImportContainerFormat)
	staged, getErr := service.Get(seed.ProjectID, queued.ID)
	require.NoError(t, getErr)
	assert.Equal(t, "uploading", staged.Status())
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L653-L665
func TestGlanceDirectImportOfMismatchedDataFailsItsTask(t *testing.T) {
	newID := sequentialIDs("00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000")
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.December, 4, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", newID)
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "import", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, "hello"))

	require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}))
	importing, err := service.Get(seed.ProjectID, queued.ID)
	require.NoError(t, err)
	tasks, err := service.ImageTasks(asMember(seed.ProjectID), queued.ID)
	require.NoError(t, err)
	data, _, err := service.Download(seed.ProjectID, queued.ID)
	require.NoError(t, err)

	assert.Equal(t, "importing", importing.Status())
	assert.EqualValues(t, 5, importing.Size)
	assert.True(t, importing.HasKnownSize())
	assert.Empty(t, importing.Checksum)
	assert.Zero(t, importing.VirtualSize)
	assert.Equal(t, map[string]string{
		"os_glance_importing_to_stores": "",
		"os_glance_failed_import":       "",
	}, importing.Properties)
	require.Len(t, tasks, 1)
	assert.Equal(t, domain.TaskStatusFailure, tasks[0].Status)
	assert.Equal(t, "Task failed due to Internal Error", tasks[0].Message)
	assert.Empty(t, data)
	assert.ErrorIs(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}), app.ErrImportNotStaged)
}
