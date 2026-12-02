package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestSubnetDescriptionFiltersAndRejectedUpdatePreserveAllocation(t *testing.T) {
	seed, service := newPortFixture()
	description := "  literal%2F+description\n説明  "
	described, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		Name: "described", Description: description,
		CIDR: netip.MustParsePrefix("10.0.0.0/24"),
	})
	require.NoError(t, err)
	port, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{
		Name: "allocated", SubnetID: &described.ID,
	})
	require.NoError(t, err)
	plain, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		Name: "plain", CIDR: netip.MustParsePrefix("10.1.0.0/24"),
	})
	require.NoError(t, err)

	assert.Equal(t, []domain.Subnet{described, plain}, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{
		Descriptions: []string{description, ""},
	}))
	assert.Equal(t, []domain.Subnet{plain}, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{
		Descriptions: []string{""},
	}))
	assert.Empty(t, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{
		Descriptions: []string{description}, Names: []string{plain.Name},
	}))
	invalidGateway := described.CIDR.Addr()
	replacement := "must not be stored"

	_, err = service.UpdateSubnet(seed.ProjectID, described.ID, app.SubnetUpdate{
		Description: &replacement, Gateway: &invalidGateway,
	})

	assert.ErrorIs(t, err, app.ErrSubnetGateway)
	retained, err := service.GetSubnet(seed.ProjectID, described.ID)
	require.NoError(t, err)
	assert.Equal(t, described, retained)
	retainedPort, err := service.GetPort(seed.ProjectID, port.ID)
	require.NoError(t, err)
	assert.Equal(t, port, retainedPort)
	assert.Equal(t, []domain.Subnet{described}, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{
		Descriptions: []string{description},
	}))
}
