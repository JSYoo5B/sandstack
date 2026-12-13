package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestDeactivateAndReactivateToggleDataAccessOnce(t *testing.T) {
	const data = "QFI\xfb\x00\x01payload"
	seed := domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityPrivate}
	now := time.Date(2026, time.December, 3, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, data, func() string { return "unused" })

	now = now.Add(time.Minute)
	deactivatedAt := now
	require.NoError(t, service.Deactivate(asMember(seed.ProjectID), seed.ID))
	now = now.Add(time.Minute)
	require.NoError(t, service.Deactivate(asMember(seed.ProjectID), seed.ID))
	deactivated, getErr := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, getErr)
	_, _, downloadErr := service.Download(seed.ProjectID, seed.ID)

	assert.Equal(t, "deactivated", deactivated.Status())
	assert.Equal(t, deactivatedAt, deactivated.UpdatedAt)
	assert.ErrorIs(t, downloadErr, app.ErrImageDeactivated)

	now = now.Add(time.Minute)
	reactivatedAt := now
	require.NoError(t, service.Reactivate(asMember(seed.ProjectID), seed.ID))
	now = now.Add(time.Minute)
	require.NoError(t, service.Reactivate(asMember(seed.ProjectID), seed.ID))
	reactivated, getErr := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, getErr)
	downloaded, _, downloadErr := service.Download(seed.ProjectID, seed.ID)

	assert.Equal(t, "active", reactivated.Status())
	assert.Equal(t, reactivatedAt, reactivated.UpdatedAt)
	assert.NoError(t, downloadErr)
	assert.Equal(t, data, downloaded)
}

func TestActivationRejectsImagesWithoutData(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	ids := []string{
		"10000000-0000-4000-8000-000000000001",
		"10000000-0000-4000-8000-000000000002",
	}
	service := app.New(seed, time.Now, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "queued", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	staged, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "staged", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), staged.ID, qcow2Data("staged")))

	for _, test := range []struct {
		name    string
		change  func(app.Caller, string) error
		imageID string
		message string
	}{
		{"deactivate queued", service.Deactivate, queued.ID, "Not allowed to deactivate image in status 'queued'"},
		{"reactivate queued", service.Reactivate, queued.ID, "Not allowed to reactivate image in status 'queued'"},
		{"deactivate uploading", service.Deactivate, staged.ID,
			"Not allowed to deactivate image in status 'uploading'"},
		{"reactivate uploading", service.Reactivate, staged.ID,
			"Not allowed to reactivate image in status 'uploading'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, err := service.Get(seed.ProjectID, test.imageID)
			require.NoError(t, err)

			err = test.change(asMember(seed.ProjectID), test.imageID)
			after, getErr := service.Get(seed.ProjectID, test.imageID)
			require.NoError(t, getErr)

			var status *app.ActivationStatusError
			require.ErrorAs(t, err, &status)
			assert.EqualError(t, err, test.message)
			assert.Equal(t, before, after)
		})
	}
}

func TestActivationIsLimitedToTheOwner(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityCommunity}
	service := app.New(seed, time.Now, "data", func() string { return "unused" })
	require.NoError(t, service.SetDeactivated(seed.ID, true))
	hidden := app.New(
		domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityPrivate},
		time.Now, "data", func() string { return "unused" },
	)

	reactivateErr := service.Reactivate(asMember("other"), seed.ID)
	deactivateErr := hidden.Deactivate(asMember("other"), seed.ID)
	missingErr := service.Deactivate(asMember(seed.ProjectID), "missing")
	current, err := service.Get("other", seed.ID)
	require.NoError(t, err)

	assert.ErrorIs(t, reactivateErr, app.ErrImageForbidden)
	assert.ErrorIs(t, deactivateErr, app.ErrImageNotFound)
	assert.ErrorIs(t, missingErr, app.ErrImageNotFound)
	assert.Equal(t, "deactivated", current.Status())
}
