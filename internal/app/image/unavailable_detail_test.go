package image_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestConcurrentImageDetailReadsConsumeOneFailure(t *testing.T) {
	seed := domain.Image{ID: "image", ProjectID: "owner", Tags: []string{"fixture"}}
	service := app.New(seed, time.Now, "image bytes", nil)
	baseline, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	const attempts = 16
	type result struct {
		image domain.Image
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, attempts)
	for range attempts {
		go func() {
			<-start
			image, err := service.GetDetail(asMember(seed.ProjectID), seed.ID)
			results <- result{image: image, err: err}
		}()
	}
	close(start)

	failures := 0
	for range attempts {
		response := <-results
		if errors.Is(response.err, app.ErrDetailUnavailable) {
			failures++
			assert.Empty(t, response.image)
			continue
		}
		assert.NoError(t, response.err)
		assert.Equal(t, baseline, response.image)
	}
	assert.Equal(t, 1, failures)
}

// Glance's image repository checks visibility before exposing image metadata.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/utils.py#L44-L74
func TestImageDetailFailureFollowsVisibilityInsteadOfOwnership(t *testing.T) {
	for _, visibility := range []string{
		domain.VisibilityPrivate, domain.VisibilityPublic, domain.VisibilityCommunity, domain.VisibilityShared,
	} {
		t.Run(visibility, func(t *testing.T) {
			seed := domain.Image{ID: "image", ProjectID: "owner", Visibility: visibility}
			service := app.New(seed, time.Now, "", nil)
			if visibility == domain.VisibilityShared {
				_, err := service.AddMember(asMember(seed.ProjectID), seed.ID, "reader")
				require.NoError(t, err)
			}
			require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

			_, foreignErr := service.GetDetail(asMember("reader"), seed.ID)
			_, ownerErr := service.GetDetail(asMember(seed.ProjectID), seed.ID)

			if visibility == domain.VisibilityPrivate {
				assert.ErrorIs(t, foreignErr, app.ErrImageNotFound)
				assert.ErrorIs(t, ownerErr, app.ErrDetailUnavailable)
			} else {
				assert.ErrorIs(t, foreignErr, app.ErrDetailUnavailable)
				assert.NoError(t, ownerErr)
			}
		})
	}
}

func TestImageDetailFailureIsIndependentOfOtherReadsAndDownloadFailure(t *testing.T) {
	seed := domain.Image{ID: "image", ProjectID: "owner"}
	service := app.New(seed, time.Now, "image bytes", nil)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDownload(seed.ID, true))
	_, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Len(t, service.List(seed.ProjectID, app.ListFilter{}), 1)
	_, err = service.CheckDownload(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	_, _, downloadFailure := service.Download(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, downloadFailure, app.ErrDownloadUnavailable)
	data, _, err := service.Download(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, "image bytes", data)

	_, detailFailure := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	assert.ErrorIs(t, detailFailure, app.ErrDetailUnavailable)
	require.NoError(t, service.SetDeactivated(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDownload(seed.ID, true))
	_, _, downloadErr := service.Download(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, downloadErr, app.ErrImageDeactivated)
	_, detailErr := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	assert.ErrorIs(t, detailErr, app.ErrDetailUnavailable)
	metadata, err := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	assert.True(t, metadata.Deactivated)
	require.NoError(t, service.SetDeactivated(seed.ID, false))
	_, _, downloadErr = service.Download(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, downloadErr, app.ErrDownloadUnavailable)
}

func TestImageDetailCancellationAndRecoveryPreserveMetadataOwnership(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Image{
		ID: "image", ProjectID: "owner", Tags: []string{"fixture"},
		Properties: map[string]string{"role": "base"}, CreatedAt: start, UpdatedAt: start,
	}
	service := app.New(seed, func() time.Time { return start.Add(time.Hour) }, "", nil)
	baseline, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, false))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, false))
	cancelled, err := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, cancelled)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	_, err = service.GetDetail(asMember(seed.ProjectID), seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	recovered, err := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	recovered.Tags[0] = "caller mutation"
	recovered.Properties["role"] = "caller mutation"
	again, err := service.GetDetail(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, again)
	assert.ErrorIs(t, service.SetUnavailableDetail("missing", true), app.ErrImageNotFound)
	assert.ErrorIs(t, service.SetUnavailableDetail("missing", false), app.ErrImageNotFound)
}

func TestImageDetailFailureSupportsCreatedImagesAndClearsOnReset(t *testing.T) {
	const createdID = "00000001-0000-4000-8000-000000000000"
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	service := app.New(seed, time.Now, "", func() string { return createdID })
	created, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "created"})
	require.NoError(t, err)
	require.NoError(t, service.SetUnavailableDetail(created.ID, true))
	_, err = service.GetDetail(asMember(seed.ProjectID), created.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	require.NoError(t, service.SetUnavailableDetail(created.ID, true))
	require.NoError(t, service.Delete(seed.ProjectID, created.ID))
	assert.ErrorIs(t, service.SetUnavailableDetail(created.ID, false), app.ErrImageNotFound)
	_, err = service.Create(seed.ProjectID, app.CreateOptions{})
	assert.ErrorIs(t, err, app.ErrImageIDGeneration)

	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.Delete(seed.ProjectID, seed.ID))
	service.Reset()
	_, err = service.GetDetail(asMember(seed.ProjectID), seed.ID)
	require.NoError(t, err)
	replacement, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "replacement"})
	require.NoError(t, err)
	require.Equal(t, created.ID, replacement.ID)
	got, err := service.GetDetail(asMember(seed.ProjectID), replacement.ID)
	require.NoError(t, err)
	assert.Equal(t, replacement, got)

	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(replacement.ID, true))
	service.Reset()
	_, err = service.GetDetail(asMember(seed.ProjectID), seed.ID)
	assert.NoError(t, err)
	_, err = service.GetDetail(asMember(seed.ProjectID), replacement.ID)
	assert.ErrorIs(t, err, app.ErrImageNotFound)
}
