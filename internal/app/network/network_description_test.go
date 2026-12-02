package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestNetworkDescriptionFiltersUseLiveStateWhileDetailIsStale(t *testing.T) {
	seed, service := newPortFixture()
	description := "  literal%2F+description\n説明  "
	created, err := service.CreateNetworkWithRequest(seed.ProjectID, app.NetworkCreate{
		Name: "described", Description: description,
	})
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(created.ID, true))
	updatedDescription := "new live description"
	updated, err := service.Update(seed.ProjectID, created.ID, app.NetworkUpdate{
		Description: &updatedDescription,
	})
	require.NoError(t, err)

	stale, err := service.GetDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, stale)
	assert.Equal(t, []domain.Network{updated}, service.List(seed.ProjectID, app.ListFilter{
		Descriptions: []string{updatedDescription},
	}))
	assert.Empty(t, service.List(seed.ProjectID, app.ListFilter{
		Descriptions: []string{description},
	}))
	assert.Empty(t, service.List(seed.ProjectID, app.ListFilter{
		Descriptions: []string{updatedDescription}, Names: []string{seed.Name},
	}))
	assert.Equal(t, []domain.Network{seed}, service.List(seed.ProjectID, app.ListFilter{
		Descriptions: []string{""},
	}))
	assert.Equal(t, []domain.Network{seed, updated}, service.List(seed.ProjectID, app.ListFilter{
		Descriptions: []string{"", updatedDescription},
	}))

	require.NoError(t, service.SetStaleDetail(created.ID, false))
	live, err := service.GetDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, updated, live)
}
