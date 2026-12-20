package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestPortDescriptionFiltersAndRejectedUpdatePreserveState(t *testing.T) {
	seed, service := newPortFixture()
	description := "  literal%2F+description\n説明  "
	described, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{
		Name: "described", Description: description,
	})
	require.NoError(t, err)
	plain, err := service.CreatePort(seed.ProjectID, seed.ID, "plain", false, nil)
	require.NoError(t, err)

	assert.Equal(t, []domain.Port{described, plain}, service.ListPorts(seed.ProjectID, app.PortListFilter{
		Descriptions: []string{description, ""},
	}))
	assert.Equal(t, []domain.Port{plain}, service.ListPorts(seed.ProjectID, app.PortListFilter{
		Descriptions: []string{""},
	}))
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{
		Descriptions: []string{description}, Names: []string{plain.Name},
	}))

	missingSubnet, replacement := fixtureID(99), "must not be stored"
	_, err = service.UpdatePort(seed.ProjectID, described.ID, app.PortUpdate{
		Description: &replacement,
		FixedIPs:    &[]app.FixedIPRequest{{SubnetID: missingSubnet}},
	})

	assert.ErrorIs(t, err, app.ErrFixedIPRequiresSubnets)
	retained, err := service.GetPort(seed.ProjectID, described.ID)
	require.NoError(t, err)
	assert.Equal(t, described, retained)
	assert.Equal(t, []domain.Port{described}, service.ListPorts(seed.ProjectID, app.PortListFilter{
		Descriptions: []string{description},
	}))
}
