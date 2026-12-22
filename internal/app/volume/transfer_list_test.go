package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func transferIDs(transfers []domain.Transfer) []string {
	ids := make([]string, len(transfers))
	for i, transfer := range transfers {
		ids[i] = transfer.ID
	}
	return ids
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3158-L3228
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/common/sqlalchemyutils.py#L62-L180
func TestListTransferPageSortsMarksAndPages(t *testing.T) {
	fixture := newTransferFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable})
	service, seed := fixture.service, fixture.seed
	var ids []string
	for _, name := range []string{"bravo", "alpha", "charlie"} {
		volume, err := service.Create(seed.ProjectID, seed.UserID, "", "", 1)
		require.NoError(t, err)
		require.NoError(t, service.CompleteCreation(volume.ID))
		created, err := service.CreateTransfer(seed.ProjectID, volume.ID, text(name), name == "alpha", false)
		require.NoError(t, err)
		ids = append(ids, created.Transfer.ID)
		fixture.tick()
	}
	limit := 1
	marker, missing := ids[2], "missing"

	newest, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		SortKeys: []string{"created_at"}, SortDirs: []string{"desc"},
	})
	require.NoError(t, err)
	byName, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		SortKeys: []string{"display_name"}, SortDirs: []string{"asc"},
	})
	require.NoError(t, err)
	bySnapshots, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		SortKeys: []string{"no_snapshots", "created_at"}, SortDirs: []string{"desc", "asc"},
	})
	require.NoError(t, err)
	afterMarker, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		SortKeys: []string{"created_at"}, SortDirs: []string{"desc"}, Marker: &marker, Limit: &limit,
	})
	require.NoError(t, err)
	offset, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		SortKeys: []string{"created_at"}, SortDirs: []string{"asc"}, Offset: 1, Limit: &limit,
	})
	require.NoError(t, err)
	filtered, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		Filters: map[string]string{"display_name": "alpha"},
	})
	require.NoError(t, err)
	nothing, err := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		MatchNothing: true, SortKeys: []string{"bogus"},
	})
	require.NoError(t, err)
	_, markerErr := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{Marker: &missing})
	_, foreignMarkerErr := service.ListTransferPage("foreign", app.TransferListOptions{Marker: &marker})
	_, keyErr := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{SortKeys: []string{"name"}})
	_, randomKeyErr := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{SortKeys: []string{"salt"}})
	_, dirErr := service.ListTransferPage(seed.ProjectID, app.TransferListOptions{
		MatchNothing: true, SortKeys: []string{"id"}, SortDirs: []string{"up"},
	})

	assert.Equal(t, []string{ids[2], ids[1], ids[0]}, transferIDs(newest))
	assert.Equal(t, []string{ids[1], ids[0], ids[2]}, transferIDs(byName))
	assert.Equal(t, []string{ids[1], ids[0], ids[2]}, transferIDs(bySnapshots))
	assert.Equal(t, []string{ids[1]}, transferIDs(afterMarker))
	assert.Equal(t, []string{ids[1]}, transferIDs(offset))
	assert.Equal(t, []string{ids[1]}, transferIDs(filtered))
	assert.Empty(t, nothing)
	assert.ErrorIs(t, markerErr, app.ErrTransferNotFound)
	assert.ErrorIs(t, foreignMarkerErr, app.ErrTransferNotFound)
	assert.ErrorIs(t, keyErr, app.ErrInvalidSortKey)
	assert.ErrorIs(t, randomKeyErr, app.ErrUnsupportedTransferSortKey)
	assert.ErrorIs(t, dirErr, app.ErrInvalidSortDirection)
}
