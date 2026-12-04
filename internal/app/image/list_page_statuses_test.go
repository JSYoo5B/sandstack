package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestImageStatusMembershipTracksUploadAndDeactivation(t *testing.T) {
	seed := domain.Image{ID: "seed", Name: "baseline", ProjectID: "owner", Visibility: domain.VisibilityPrivate}
	ids := []string{"10000000-0000-4000-8000-000000000000", "20000000-0000-4000-8000-000000000000"}
	service := app.New(seed, time.Now, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	options := app.CreateOptions{
		Name: "candidate", Visibility: domain.VisibilityPrivate,
		ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	}
	queued, err := service.Create(seed.ProjectID, options)
	require.NoError(t, err)
	_, err = service.Create("foreign", options)
	require.NoError(t, err)
	filter := app.ListFilter{
		Names: map[string]struct{}{queued.Name: {}}, Owner: &seed.ProjectID,
		Statuses: map[string]struct{}{"queued": {}, "active": {}},
	}
	assert.Equal(t, []domain.Image{queued}, service.List(seed.ProjectID, filter))
	for _, statuses := range []map[string]struct{}{{}, {"unknown": {}}, {"ACTIVE": {}}, {"active": {}}} {
		only := filter
		only.Statuses = statuses
		assert.Empty(t, service.List(seed.ProjectID, only))
	}
	unrestricted := filter
	unrestricted.Statuses = nil
	assert.Equal(t, []domain.Image{queued}, service.List(seed.ProjectID, unrestricted))

	require.NoError(t, service.Upload(seed.ProjectID, queued.ID, qcow2Data("payload")))
	active, err := service.Get(seed.ProjectID, queued.ID)
	require.NoError(t, err)
	require.Equal(t, "active", active.Status())
	assert.Equal(t, []domain.Image{active}, service.List(seed.ProjectID, filter))
	queuedOnly := filter
	queuedOnly.Statuses = map[string]struct{}{"queued": {}}
	assert.Empty(t, service.List(seed.ProjectID, queuedOnly))

	fixtureFilter := app.ListFilter{
		Names: map[string]struct{}{seed.Name: {}}, Owner: &seed.ProjectID,
		Statuses: map[string]struct{}{"active": {}},
	}
	assert.Equal(t, []domain.Image{seed}, service.List(seed.ProjectID, fixtureFilter))
	require.NoError(t, service.SetDeactivated(seed.ID, true))
	deactivated, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Empty(t, service.List(seed.ProjectID, fixtureFilter))
	deactivatedOnly := fixtureFilter
	deactivatedOnly.Statuses = map[string]struct{}{"deactivated": {}}
	assert.Equal(t, []domain.Image{deactivated}, service.List(seed.ProjectID, deactivatedOnly))
	assert.Equal(t, []domain.Image{active}, service.List(seed.ProjectID, filter))
	require.NoError(t, service.SetDeactivated(seed.ID, false))
	reactivated, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{reactivated}, service.List(seed.ProjectID, fixtureFilter))
	assert.Empty(t, service.List(seed.ProjectID, deactivatedOnly))
}
