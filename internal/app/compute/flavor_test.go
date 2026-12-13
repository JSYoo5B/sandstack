package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func newFlavorService() *app.Service {
	now := func() time.Time { return time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC) }
	return app.New(domain.Server{ID: "fixture", ProjectID: "owner"}, now, nil).
		WithFlavorIDs(sequence("40000000-0000-4000-8000-"))
}

func flavorIDs(flavors []domain.Flavor) []string {
	ids := make([]string, len(flavors))
	for i, flavor := range flavors {
		ids[i] = flavor.ID
	}
	return ids
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L143-L171
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/flavors.py#L58-L60
func TestCreateFlavorGeneratesIDsAndRefusesDuplicates(t *testing.T) {
	service := newFlavorService()

	generated, err := service.CreateFlavor(app.FlavorCreate{Name: "generated", RAMMiB: 64, VCPUs: 1, Public: true})
	require.NoError(t, err)
	_, idErr := service.CreateFlavor(app.FlavorCreate{ID: generated.ID, Name: "other", RAMMiB: 64, VCPUs: 1})
	_, nameErr := service.CreateFlavor(app.FlavorCreate{ID: "named", Name: "m1.tiny", RAMMiB: 64, VCPUs: 1})

	assert.Equal(t, "40000000-0000-4000-8000-000000000001", generated.ID)
	assert.ErrorIs(t, idErr, app.ErrFlavorConflict)
	assert.EqualError(t, idErr, "Flavor with ID "+generated.ID+" already exists.")
	assert.ErrorIs(t, nameErr, app.ErrFlavorConflict)
	assert.EqualError(t, nameErr, "Flavor with name m1.tiny already exists.")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L277-L289
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L600-L635
func TestPrivateFlavorsFollowProjectAccess(t *testing.T) {
	service := newFlavorService()
	admin := app.FlavorAccess{ProjectID: "admin", Admin: true}
	granted := app.FlavorAccess{ProjectID: "granted"}
	stranger := app.FlavorAccess{ProjectID: "stranger"}
	public, private := true, false
	_, err := service.CreateFlavor(app.FlavorCreate{ID: "private", Name: "private", RAMMiB: 64, VCPUs: 1})
	require.NoError(t, err)

	projects, err := service.AddFlavorAccess(admin, "private", "granted", true)
	require.NoError(t, err)
	_, repeated := service.AddFlavorAccess(admin, "private", "granted", true)
	_, publicGrant := service.AddFlavorAccess(admin, "1", "granted", true)

	assert.Equal(t, []string{"granted"}, projects)
	assert.EqualError(t, repeated,
		"Flavor access already exists for flavor 3 and project granted combination.")
	assert.EqualError(t, publicGrant, "Can not add access to a public flavor.")
	_, err = service.FindFlavor(granted, "private")
	assert.NoError(t, err)
	_, err = service.FindFlavor(stranger, "private")
	assert.EqualError(t, err, "Flavor private could not be found.")
	assert.Equal(t, []string{"1", "2", "private"},
		flavorIDs(service.ListFlavors(granted, app.FlavorFilter{Public: &public, EnabledOnly: true})))
	assert.Equal(t, []string{"1", "2"},
		flavorIDs(service.ListFlavors(stranger, app.FlavorFilter{Public: &public, EnabledOnly: true})))
	assert.Equal(t, []string{"1", "2"}, flavorIDs(service.ListFlavors(admin, app.FlavorFilter{Public: &public})))
	assert.Equal(t, []string{"private"}, flavorIDs(service.ListFlavors(admin, app.FlavorFilter{Public: &private})))
	assert.Equal(t, []string{"1", "2", "private"}, flavorIDs(service.ListFlavors(admin, app.FlavorFilter{})))

	projects, err = service.RemoveFlavorAccess(admin, "private", "granted")
	require.NoError(t, err)
	_, missing := service.RemoveFlavorAccess(admin, "private", "granted")

	assert.Empty(t, projects)
	assert.EqualError(t, missing, "Flavor access not found for 3 / granted combination.")
	_, err = service.FindFlavor(granted, "private")
	assert.ErrorIs(t, err, app.ErrFlavorNotFound)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L179-L196
func TestResetRemovesCreatedFlavorsAndRestoresSeeds(t *testing.T) {
	service := newFlavorService()
	admin := app.FlavorAccess{Admin: true}
	_, err := service.CreateFlavor(app.FlavorCreate{ID: "runtime", Name: "runtime", RAMMiB: 64, VCPUs: 1})
	require.NoError(t, err)
	require.NoError(t, service.MergeFlavorExtraSpecs(admin, "1", map[string]string{"hw:cpu_policy": "dedicated"}))
	require.NoError(t, service.DeleteFlavor(app.FixtureSmallFlavorID))
	retired, err := service.GetFlavor(app.FixtureSmallFlavorID)
	require.NoError(t, err)
	assert.Equal(t, "m1.small", retired.Name)

	service.Reset()

	assert.Equal(t, []string{"1", "2"}, flavorIDs(service.ListFlavors(admin, app.FlavorFilter{})))
	specs, err := service.FlavorExtraSpecs(admin, "1")
	require.NoError(t, err)
	assert.Empty(t, specs)
	created, err := service.CreateFlavor(app.FlavorCreate{ID: "again", Name: "again", RAMMiB: 64, VCPUs: 1})
	require.NoError(t, err)
	_, err = service.AddFlavorAccess(admin, created.ID, "project", true)
	require.NoError(t, err)
	_, repeated := service.AddFlavorAccess(admin, created.ID, "project", true)
	assert.EqualError(t, repeated, "Flavor access already exists for flavor 3 and project project combination.")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_manage.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_access.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_extra_specs.py
func TestFlavorManagementRulesRequireAdmin(t *testing.T) {
	computePolicy := newComputePolicy(t)
	member := projectCredentials("member", "reader")
	admin := projectCredentials("admin", "member", "reader")
	for _, rule := range []string{
		"os_compute_api:os-flavor-manage:create",
		"os_compute_api:os-flavor-manage:update",
		"os_compute_api:os-flavor-manage:delete",
		"os_compute_api:os-flavor-access",
		"os_compute_api:os-flavor-access:add_tenant_access",
		"os_compute_api:os-flavor-access:remove_tenant_access",
		"os_compute_api:os-flavor-extra-specs:create",
		"os_compute_api:os-flavor-extra-specs:update",
		"os_compute_api:os-flavor-extra-specs:delete",
	} {
		t.Run(rule, func(t *testing.T) {
			memberErr := computePolicy.Authorize(rule, member, policy.Target{})
			adminErr := computePolicy.Authorize(rule, admin, policy.Target{})

			assert.EqualError(t, memberErr, "Policy doesn't allow "+rule+" to be performed.")
			assert.NoError(t, adminErr)
		})
	}
}
