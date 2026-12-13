package image_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestAddTagIsIdempotentAndRefreshesUpdatedAt(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Tags: []string{"existing"}}
	now := time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", func() string { return "unused" })

	now = now.Add(time.Minute)
	require.NoError(t, service.AddTag(asMember(seed.ProjectID), seed.ID, "added"))
	added, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, []string{"added", "existing"}, added.Tags)
	assert.Equal(t, now, added.UpdatedAt)

	now = now.Add(time.Minute)
	require.NoError(t, service.AddTag(asMember(seed.ProjectID), seed.ID, "added"))
	repeated, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, []string{"added", "existing"}, repeated.Tags)
	assert.Equal(t, now, repeated.UpdatedAt)
}

func TestRemoveTagDeletesOnlyPresentTags(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Tags: []string{"keep", "drop"}}
	now := time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", func() string { return "unused" })

	now = now.Add(time.Minute)
	require.NoError(t, service.RemoveTag(asMember(seed.ProjectID), seed.ID, "drop"))
	removed, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, []string{"keep"}, removed.Tags)
	assert.Equal(t, now, removed.UpdatedAt)

	err = service.RemoveTag(asMember(seed.ProjectID), seed.ID, "drop")
	unchanged, getErr := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, getErr)

	assert.ErrorIs(t, err, app.ErrImageTagNotFound)
	assert.Equal(t, removed, unchanged)
}

func TestAddTagEnforcesTheTagQuota(t *testing.T) {
	tags := make([]string, app.MaxImageTags)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%03d", i)
	}
	seed := domain.Image{ID: "seed", ProjectID: "owner", Tags: tags}
	service := app.New(seed, time.Now, "", func() string { return "unused" })
	before, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	existingErr := service.AddTag(asMember(seed.ProjectID), seed.ID, tags[0])
	overErr := service.AddTag(asMember(seed.ProjectID), seed.ID, "one-more")
	after, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.NoError(t, existingErr)
	var limit *app.TagLimitError
	require.ErrorAs(t, overErr, &limit)
	assert.Equal(t, app.TagLimitError{Attempted: 129, Maximum: 128}, *limit)
	assert.Equal(t, before.Tags, after.Tags)
}

func TestTagChangesRequireTheOwnerProject(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityPublic, Tags: []string{"kept"}}
	service := app.New(seed, time.Now, "", func() string { return "00000001-0000-4000-8000-000000000000" })
	private, err := service.Create(seed.ProjectID, app.CreateOptions{Visibility: domain.VisibilityPrivate})
	require.NoError(t, err)

	for _, test := range []struct {
		name    string
		imageID string
		want    error
	}{
		{"visible image", seed.ID, app.ErrImageForbidden},
		{"hidden image", private.ID, app.ErrImageNotFound},
		{"unknown image", "missing", app.ErrImageNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			addErr := service.AddTag(asMember("foreign"), test.imageID, "new")
			removeErr := service.RemoveTag(asMember("foreign"), test.imageID, "kept")

			assert.ErrorIs(t, addErr, test.want)
			assert.ErrorIs(t, removeErr, test.want)
		})
	}
	unchanged, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"kept"}, unchanged.Tags)
}
