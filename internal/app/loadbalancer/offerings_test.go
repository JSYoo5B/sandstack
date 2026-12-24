package loadbalancer_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// fakeHosting offers one flavor, zone, and image tag, all named "known".
type fakeHosting struct{}

func (fakeHosting) HasComputeFlavor(id string) bool { return id == "known" }

func (fakeHosting) HasComputeZone(name string) bool { return name == "known" }

func (fakeHosting) HasImageTag(tag string) bool { return tag == "known" }

func pointer[T any](value T) *T { return &value }

func given[T any](value T) app.Field[T] { return app.Field[T]{Given: true, Value: &value} }

func createOffering(t *testing.T, service *app.Service, kind app.OfferingKind, name, data string) domain.Offering {
	t.Helper()
	profile, err := service.CreateProfile(admin, kind, app.ProfileCreate{
		Name: &name, Provider: pointer("amphora"), Data: &data,
	})
	require.NoError(t, err)
	offering, err := service.CreateOffering(admin, kind, app.OfferingCreate{
		Name: &name, Enabled: pointer(true), ProfileID: &profile.ID,
	})
	require.NoError(t, err)
	return offering
}

func TestProfileDataFollowsTheDriverSchema(t *testing.T) {
	const unsupported = "Provider 'amphora' does not support a requested option: "
	const reported = "Provider 'amphora' reports error: "
	for name, test := range map[string]struct {
		kind    app.OfferingKind
		data    string
		refusal app.ErrorKind
		message string
	}{
		"no JSON": {
			data: "{", refusal: app.KindInvalid, message: "{ is not a valid option for flavor_data",
		},
		"no object": {
			data: "[1]", refusal: app.KindUnsupported, message: unsupported + "[1] is not of type 'object'",
		},
		"unknown keys": {
			data: `{"b":1,"a":2}`, refusal: app.KindUnsupported,
			message: unsupported + "Additional properties are not allowed ('a', 'b' were unexpected)",
		},
		"wrong type": {
			data: `{"sriov_vip":"yes"}`, refusal: app.KindUnsupported,
			message: unsupported + "sriov_vip 'yes' is not of type 'boolean'",
		},
		"unknown topology": {
			data: `{"loadbalancer_topology":"RING"}`, refusal: app.KindUnsupported,
			message: unsupported + "loadbalancer_topology 'RING' is not one of ['ACTIVE_STANDBY', 'SINGLE']",
		},
		"missing compute flavor": {
			data: `{"compute_flavor":"none"}`, refusal: app.KindDriver,
			message: reported + "Nova flavor none not found.",
		},
		"missing image": {
			data: `{"amp_image_tag":"none"}`, refusal: app.KindDriver,
			message: reported + "Failed to find an image with tag none due to: " +
				"Failed to retrieve image with none tag.",
		},
		"missing compute zone": {
			kind: app.AvailabilityZones, data: `{"compute_zone":"none"}`, refusal: app.KindDriver,
			message: reported + "Nova availability zone none not found.",
		},
		"missing network": {
			kind: app.AvailabilityZones, data: `{"valid_vip_networks":["none"]}`, refusal: app.KindDriver,
			message: reported + "network not found (network id: none).",
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := newService(t)

			_, err := service.CreateProfile(admin, test.kind, app.ProfileCreate{
				Name: pointer("profile"), Provider: pointer("amphora"), Data: &test.data,
			})

			assertRefused(t, err, test.refusal, test.message)
		})
	}
	service, _ := newService(t)
	createOffering(t, service, app.Flavors, "full", `{"loadbalancer_topology":"SINGLE","compute_flavor":"known",`+
		`"amp_image_tag":"known","sriov_vip":false,"allow_member_sriov":true}`)
	createOffering(t, service, app.AvailabilityZones, "full", `{"compute_zone":"known","volume_zone":"any",`+
		`"management_network":"network","valid_vip_networks":["network"]}`)
}

func TestFlavorDecidesTheProvider(t *testing.T) {
	service, _ := newService(t)
	flavor := createOffering(t, service, app.Flavors, "small", `{}`)
	create := func(change func(*app.LoadBalancerCreate)) (app.LoadBalancerView, error) {
		request := app.LoadBalancerCreate{VIP: app.VIPRequest{SubnetID: subnetID}}
		change(&request)
		return service.CreateLoadBalancer(member, request)
	}

	created, err := create(func(r *app.LoadBalancerCreate) { r.FlavorID = given(flavor.ID) })
	require.NoError(t, err)
	_, mismatch := create(func(r *app.LoadBalancerCreate) {
		r.FlavorID, r.Provider = given(flavor.ID), given("octavia")
	})
	_, unknown := create(func(r *app.LoadBalancerCreate) { r.FlavorID = given("none") })
	_, null := create(func(r *app.LoadBalancerCreate) { r.FlavorID = app.Field[string]{Given: true} })
	_, provider := create(func(r *app.LoadBalancerCreate) { r.Provider = given("ovn") })
	_, zone := create(func(r *app.LoadBalancerCreate) { r.AvailabilityZone = given("none") })
	_, err = service.UpdateOffering(admin, app.Flavors, flavor.ID, app.OfferingUpdate{Enabled: given(false)})
	require.NoError(t, err)
	_, disabled := create(func(r *app.LoadBalancerCreate) { r.FlavorID = given(flavor.ID) })
	inUse := service.DeleteOffering(admin, app.Flavors, flavor.ID)
	require.NoError(t, service.DeleteLoadBalancer(member, created.ID, false))
	unused := service.DeleteOffering(admin, app.Flavors, flavor.ID)

	assert.Equal(t, flavor.ID, created.FlavorID)
	assert.Equal(t, "amphora", created.Provider)
	assertRefused(t, mismatch, app.KindInvalid,
		"Flavor '"+flavor.ID+"' is not compatible with provider 'octavia'")
	assertRefused(t, unknown, app.KindInvalid, "Validation failure: Invalid flavor_id.")
	assertRefused(t, null, app.KindInvalid, "Validation failure: Invalid flavor_id.")
	assertRefused(t, provider, app.KindInvalid, "Provider 'ovn' is not enabled.")
	assertRefused(t, zone, app.KindInvalid, "Validation failure: Invalid availability zone.")
	assertRefused(t, disabled, app.KindInvalid,
		"The selected flavor is not allowed in this deployment: "+flavor.ID)
	assertRefused(t, inUse, app.KindConflict, "Flavor "+flavor.ID+" is in use and cannot be modified.")
	assert.NoError(t, unused)
}

func TestFlavorAllowsDirectPorts(t *testing.T) {
	service, _ := newService(t)
	flavor := createOffering(t, service, app.Flavors, "fast", `{"sriov_vip":true,"allow_member_sriov":true}`)
	plain := createPool(t, service, createBalancer(t, service).ID)
	request := app.MemberCreate{Address: "10.0.0.50", ProtocolPort: 80, Weight: 1, RequestSRIOV: true}

	balancer, err := service.CreateLoadBalancer(member, app.LoadBalancerCreate{
		VIP: app.VIPRequest{SubnetID: subnetID}, FlavorID: given(flavor.ID),
	})
	require.NoError(t, err)
	pool := createPool(t, service, balancer.ID)
	allowed, err := service.CreateMember(member, pool.ID, request)
	require.NoError(t, err)
	_, refused := service.CreateMember(member, plain.ID, request)
	batch := service.ReplaceMembers(member, plain.ID, []app.MemberCreate{request}, false)

	const message = "The load balancer flavor does not allow SR-IOV member ports."
	assert.True(t, balancer.VIP.Direct)
	assert.True(t, allowed.Direct)
	assertRefused(t, refused, app.KindInvalid, message)
	assertRefused(t, batch, app.KindInvalid, message)
}

func TestAvailabilityZoneLimitsVIPNetworks(t *testing.T) {
	service, networking := newService(t)
	zone := createOffering(t, service, app.AvailabilityZones, "edge", `{"valid_vip_networks":["network"]}`)
	networking.ports["mine"] = app.Port{
		ID: "mine", NetworkID: "elsewhere", FixedIPs: []app.FixedIP{{SubnetID: subnetID, Address: "10.0.0.7"}},
	}
	create := func(vip app.VIPRequest) (app.LoadBalancerView, error) {
		return service.CreateLoadBalancer(member, app.LoadBalancerCreate{
			VIP: vip, AvailabilityZone: given(zone.Name),
		})
	}

	created, err := create(app.VIPRequest{SubnetID: subnetID})
	require.NoError(t, err)
	_, refused := create(app.VIPRequest{PortID: "mine"})

	assert.Equal(t, "edge", created.AvailabilityZone)
	assertRefused(t, refused, app.KindInvalid, "Validation failure: Supplied VIP network_id is not allowed "+
		"by the configuration of this deployment.")
	assertRefused(t, service.DeleteOffering(admin, app.AvailabilityZones, "edge"), app.KindConflict,
		"Availability Zone edge is in use and cannot be modified.")
}

func TestProfilesInUseKeepTheirSettings(t *testing.T) {
	service, _ := newService(t)
	flavor := createOffering(t, service, app.Flavors, "small", `{}`)

	_, dataErr := service.UpdateProfile(admin, app.Flavors, flavor.ProfileID, app.ProfileUpdate{Data: given(`{}`)})
	renamed, err := service.UpdateProfile(
		admin, app.Flavors, flavor.ProfileID, app.ProfileUpdate{Name: given("renamed")})
	require.NoError(t, err)
	deleteErr := service.DeleteProfile(admin, app.Flavors, flavor.ProfileID)
	_, duplicateErr := service.CreateOffering(admin, app.Flavors, app.OfferingCreate{
		Name: pointer("small"), Enabled: pointer(true), ProfileID: &flavor.ProfileID,
	})
	_, orphanErr := service.CreateOffering(admin, app.Flavors, app.OfferingCreate{
		Name: pointer("orphan"), Enabled: pointer(true), ProfileID: pointer("none"),
	})

	inUse := "Flavor profile " + flavor.ProfileID + " is in use and cannot be modified."
	assertRefused(t, dataErr, app.KindConflict, inUse)
	assert.Equal(t, "renamed", renamed.Name)
	assertRefused(t, deleteErr, app.KindConflict, inUse)
	assertRefused(t, duplicateErr, app.KindConflict, "A flavor of small already exists.")
	assertRefused(t, orphanErr, app.KindInternal,
		"Cannot add or update a child row: a foreign key constraint fails")
}

func TestOnlyAdministratorsManageOfferings(t *testing.T) {
	service, _ := newService(t)
	flavor := createOffering(t, service, app.Flavors, "small", `{}`)

	listed, listErr := service.ListOfferings(reader, app.Flavors)
	_, providersErr := service.ListProviders(reader)
	_, profilesErr := service.ListProfiles(member, app.Flavors)
	_, capabilitiesErr := service.ListCapabilities(member, app.Flavors, "amphora")
	deleteErr := service.DeleteOffering(member, app.Flavors, flavor.ID)
	service.Reset()
	remaining, err := service.ListOfferings(reader, app.Flavors)

	const forbidden = "Policy does not allow this request to be performed."
	require.NoError(t, listErr)
	assert.Len(t, listed, 1)
	assert.NoError(t, providersErr)
	assertRefused(t, profilesErr, app.KindForbidden, forbidden)
	assertRefused(t, capabilitiesErr, app.KindForbidden, forbidden)
	assertRefused(t, deleteErr, app.KindForbidden, forbidden)
	require.NoError(t, err)
	assert.Empty(t, remaining)
}
