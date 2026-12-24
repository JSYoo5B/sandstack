package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/migrations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/migrations.py#L20-L32
func TestGophercloudMigrationOwnerFiltersNeedTheirMicroversion(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	resizeFixtureServer(t, instance, member)
	missing := "missing"
	list := func(microversion string) []migrations.Migration {
		t.Helper()
		client := adminComputeClient(t, instance, microversion)
		pages, err := migrations.List(client, migrations.ListOpts{UserID: &missing}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := migrations.ExtractMigrations(pages)
		require.NoError(t, err)
		return listed
	}

	dropped := list("2.58")
	filtered := list("2.80")

	assert.Len(t, dropped, 1)
	assert.Empty(t, filtered)
}
