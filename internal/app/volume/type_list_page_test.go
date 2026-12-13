package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestVolumeTypePaginationIgnoresAnUnknownMarker(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project"}
	service := app.New(seed, time.Now, nil)
	standard, err := service.GetVolumeType("default")
	require.NoError(t, err)
	cinderDefault, err := service.GetVolumeType(cinderDefaultTypeID)
	require.NoError(t, err)
	empty := app.VolumeTypePage{Types: []domain.VolumeType{}}

	page := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Limit: 1, Offset: 0})
	assert.Equal(t, app.VolumeTypePage{Types: []domain.VolumeType{standard}, NextMarker: standard.ID}, page)
	page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Marker: &standard.ID, Limit: 1, Offset: 0})
	assert.Equal(t, app.VolumeTypePage{Types: []domain.VolumeType{cinderDefault}, NextMarker: cinderDefault.ID}, page)
	page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Marker: &cinderDefault.ID, Limit: 1, Offset: 0})
	assert.Equal(t, empty, page)
	page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Limit: 2, Offset: 0})
	assert.Equal(t, app.VolumeTypePage{
		Types: []domain.VolumeType{standard, cinderDefault}, NextMarker: cinderDefault.ID,
	}, page)
	page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Limit: 3, Offset: 0})
	assert.Equal(t, app.VolumeTypePage{Types: []domain.VolumeType{standard, cinderDefault}}, page)
	page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Limit: 0, Offset: 0})
	assert.Equal(t, empty, page)

	for _, marker := range []string{"", "default", standard.Name, cinderDefault.Name, "missing"} {
		page = service.ListVolumeTypesPage(app.VolumeTypeListOptions{Marker: &marker, Limit: -1, Offset: 0})
		assert.Equal(t, app.VolumeTypePage{Types: []domain.VolumeType{standard, cinderDefault}}, page, marker)
	}
}
