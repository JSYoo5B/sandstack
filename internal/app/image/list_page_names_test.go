package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestImageNameMembershipTracksLiteralNamesAndRenames(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner", Visibility: domain.VisibilityPrivate}
	ids := []string{
		"10000000-0000-4000-8000-000000000000",
		"20000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return time.Unix(1, 0) }, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	ubuntu, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "ubuntu"})
	require.NoError(t, err)
	literal, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "eq:ubuntu"})
	require.NoError(t, err)
	padded, err := service.Create(seed.ProjectID, app.CreateOptions{Name: " ubuntu "})
	require.NoError(t, err)
	assert.ElementsMatch(t, []domain.Image{seed, ubuntu, literal, padded}, service.List(seed.ProjectID, app.ListFilter{}))
	assert.Empty(t, service.List(seed.ProjectID, app.ListFilter{Names: map[string]struct{}{}}))
	names := map[string]struct{}{"": {}, literal.Name: {}}
	assert.ElementsMatch(t, []domain.Image{seed, literal}, service.List(seed.ProjectID, app.ListFilter{Names: names}))
	queued := "queued"
	filter := app.ListFilter{Names: names, Statuses: map[string]struct{}{queued: {}}, Owner: &seed.ProjectID}
	assert.Equal(t, []domain.Image{literal}, service.List(seed.ProjectID, filter))
	assert.Empty(t, service.List("foreign", filter))

	renamed, err := service.Update(asMember(seed.ProjectID), literal.ID, app.ImageUpdate{Name: &ubuntu.Name})
	require.NoError(t, err)
	assert.Empty(t, service.List(seed.ProjectID, filter))
	page, err := service.ListPage(seed.ProjectID, app.PageOptions{
		Filter: app.ListFilter{Names: map[string]struct{}{ubuntu.Name: {}}},
		Marker: &renamed.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{ubuntu}, page.Images)
	empty := ""
	renamed, err = service.Update(asMember(seed.ProjectID), literal.ID, app.ImageUpdate{Name: &empty})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{renamed}, service.List(seed.ProjectID, filter))
}
