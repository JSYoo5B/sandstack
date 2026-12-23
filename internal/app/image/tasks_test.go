package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestImportRecordsFinishedTaskForOwnerProject(t *testing.T) {
	newID := sequentialIDs("00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000")
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.December, 3, 4, 5, 6, 789000000, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", newID)
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "import", Visibility: domain.VisibilityCommunity,
		ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, qcow2Data("bytes")))
	request := map[string]any{"method": map[string]any{"name": "glance-direct", "uri": ""}}
	before, err := service.ImageTasks(asMember(seed.ProjectID), queued.ID)
	require.NoError(t, err)
	require.Empty(t, before)

	require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{
		UserID: "user", RequestID: "req-import", Request: request,
	}))
	tasks, err := service.ImageTasks(asMember(seed.ProjectID), queued.ID)
	require.NoError(t, err)
	foreign, foreignErr := service.ImageTasks(asMember("foreign"), queued.ID)

	finished := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	assert.Equal(t, []domain.ImportTask{{
		ID:        "00000002-0000-4000-8000-000000000000",
		Status:    domain.TaskStatusSuccess,
		Owner:     seed.ProjectID,
		ImageID:   queued.ID,
		UserID:    "user",
		RequestID: "req-import",
		Request:   request,
		CreatedAt: finished,
		UpdatedAt: finished,
		ExpiresAt: finished.Add(48 * time.Hour),
	}}, tasks)
	assert.NoError(t, foreignErr)
	assert.Empty(t, foreign)
}

func TestImageTasksExpireAfterTimeToLive(t *testing.T) {
	newID := sequentialIDs("00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000")
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", newID)
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "import", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, qcow2Data("bytes")))
	require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}))

	now = now.Add(app.TaskTimeToLive)
	atExpiry, err := service.ImageTasks(asMember(seed.ProjectID), queued.ID)
	require.NoError(t, err)
	now = now.Add(time.Second)
	expired, err := service.ImageTasks(asMember(seed.ProjectID), queued.ID)
	require.NoError(t, err)

	assert.Len(t, atExpiry, 1)
	assert.Empty(t, expired)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1884-L1894
func TestRecordingAnImportTaskRemovesExpiredTasks(t *testing.T) {
	newID := sequentialIDs("00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000",
		"00000003-0000-4000-8000-000000000000", "00000004-0000-4000-8000-000000000000")
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	start := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	now := start
	service := app.New(seed, func() time.Time { return now }, "", newID)
	imported := func() string {
		t.Helper()
		queued, err := service.Create(seed.ProjectID, app.CreateOptions{
			Name: "import", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
		})
		require.NoError(t, err)
		require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, qcow2Data("bytes")))
		require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{}))
		return queued.ID
	}
	first := imported()

	now = start.Add(app.TaskTimeToLive + time.Second)
	imported()
	now = start
	tasks, err := service.ImageTasks(asMember(seed.ProjectID), first)
	require.NoError(t, err)

	assert.Empty(t, tasks)
}

func TestImageTasksRequireVisibleImage(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityPrivate}
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", func() string { return "unused" })

	seedTasks, seedErr := service.ImageTasks(asMember(seed.ProjectID), seed.ID)
	_, foreignErr := service.ImageTasks(asMember("foreign"), seed.ID)
	_, missingErr := service.ImageTasks(asMember(seed.ProjectID), "missing")

	assert.NoError(t, seedErr)
	assert.Empty(t, seedTasks)
	assert.ErrorIs(t, foreignErr, app.ErrImageNotFound)
	assert.ErrorIs(t, missingErr, app.ErrImageNotFound)
}

func sequentialIDs(ids ...string) func() string {
	return func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	}
}
