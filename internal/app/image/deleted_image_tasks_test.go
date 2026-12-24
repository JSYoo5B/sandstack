package image

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// An unfinished task has no expiry, and nothing shows the tasks of a deleted image.
func TestDeletingAnImageDropsItsImportTasks(t *testing.T) {
	const id = "00000001-0000-4000-8000-000000000000"
	service := New(domain.Image{ID: "seed", ProjectID: "owner"}, time.Now, "seed", func() string { return id })
	owner := Caller{ProjectID: "owner", Roles: []string{"member"}}
	queued, err := service.Create("owner", CreateOptions{
		ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatRaw,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(owner, queued.ID, "bytes"))
	service.SetHoldImports(true)
	require.NoError(t, service.Import(owner, queued.ID, ImportCaller{}))
	require.Len(t, service.tasks, 1)

	require.NoError(t, service.DeleteImage(owner, queued.ID))

	assert.Empty(t, service.tasks)
}
