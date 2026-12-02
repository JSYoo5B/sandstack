package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L153-L187
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestFloatingIPOwnerFiltersCannotExpandProjectVisibility(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/28")
	owned, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	foreign, err := service.CreateFloatingIP("other-project", app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	mixedOwners := []string{seed.ProjectID, foreign.ProjectID}

	assert.Equal(t, []domain.FloatingIP{owned}, service.ListFloatingIPs(seed.ProjectID, app.FloatingIPListFilter{
		ProjectIDs: mixedOwners, TenantIDs: mixedOwners,
	}))
	assert.Equal(t, []domain.FloatingIP{foreign}, service.ListFloatingIPs(foreign.ProjectID, app.FloatingIPListFilter{
		ProjectIDs: mixedOwners, TenantIDs: mixedOwners,
	}))
	assert.Empty(t, service.ListFloatingIPs(seed.ProjectID, app.FloatingIPListFilter{
		ProjectIDs: []string{foreign.ProjectID},
	}))
	assert.Empty(t, service.ListFloatingIPs(seed.ProjectID, app.FloatingIPListFilter{
		ProjectIDs: []string{seed.ProjectID}, TenantIDs: []string{foreign.ProjectID},
	}))
	assert.Empty(t, service.ListFloatingIPs(seed.ProjectID, app.FloatingIPListFilter{
		ProjectIDs: []string{foreign.ProjectID}, TenantIDs: []string{seed.ProjectID},
	}))
}
