package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/bgp/peers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/bgp/speakers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/bgpvpns"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/dns"
	fwgroups "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/fwaas_v2/groups"
	fwpolicies "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/fwaas_v2/policies"
	fwrules "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/fwaas_v2/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/addressscopes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/portforwarding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/mtu"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/networkipavailabilities"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portstrustedvif"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/addressgroups"
	secgroups "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	secrules "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/segments"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/taas/tapmirrors"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vlantransparent"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vpnaas/endpointgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vpnaas/ikepolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vpnaas/ipsecpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vpnaas/services"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vpnaas/siteconnections"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const absentNetworkID = "00000000-0000-0000-0000-000000000001"

// Pecan finds no controller for the collections of plugins that are not loaded.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/controllers/root.py#L121-L148
func TestGophercloudPluginResourcesAreNotFound(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()

	for name, pager := range map[string]pagination.Pager{
		"BGP peers":            peers.List(client),
		"BGP speakers":         speakers.List(client),
		"BGP speaker agents":   agents.ListDRAgentHostingBGPSpeakers(client, absentNetworkID),
		"BGP agent speakers":   agents.ListBGPSpeakers(client, absentNetworkID),
		"BGP routes":           speakers.GetAdvertisedRoutes(client, absentNetworkID),
		"BGP VPNs":             bgpvpns.List(client, bgpvpns.ListOpts{}),
		"BGP VPN networks":     bgpvpns.ListNetworkAssociations(client, absentNetworkID, bgpvpns.ListNetworkAssociationsOpts{}),
		"BGP VPN routers":      bgpvpns.ListRouterAssociations(client, absentNetworkID, bgpvpns.ListRouterAssociationsOpts{}),
		"BGP VPN ports":        bgpvpns.ListPortAssociations(client, absentNetworkID, bgpvpns.ListPortAssociationsOpts{}),
		"firewall groups":      fwgroups.List(client, fwgroups.ListOpts{}),
		"firewall policies":    fwpolicies.List(client, fwpolicies.ListOpts{}),
		"firewall rules":       fwrules.List(client, fwrules.ListOpts{}),
		"tap mirrors":          tapmirrors.List(client, tapmirrors.ListOpts{}),
		"VPN endpoint groups":  endpointgroups.List(client, endpointgroups.ListOpts{}),
		"VPN IKE policies":     ikepolicies.List(client, ikepolicies.ListOpts{}),
		"VPN IPsec policies":   ipsecpolicies.List(client, ipsecpolicies.ListOpts{}),
		"VPN services":         services.List(client, services.ListOpts{}),
		"VPN site connections": siteconnections.List(client, siteconnections.ListOpts{}),
	} {
		_, err := pager.AllPages(ctx)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%s: %v", name, err)
	}
	for name, err := range map[string]error{
		"BGP peer":            peers.Get(ctx, client, absentNetworkID).Err,
		"BGP speaker":         speakers.Get(ctx, client, absentNetworkID).Err,
		"BGP peer removal":    peers.Delete(ctx, client, absentNetworkID).Err,
		"BGP agent schedule":  agents.ScheduleBGPSpeaker(ctx, client, absentNetworkID, agents.ScheduleBGPSpeakerOpts{SpeakerID: absentNetworkID}).Err,
		"BGP VPN":             bgpvpns.Create(ctx, client, bgpvpns.CreateOpts{Name: "vpn"}).Err,
		"firewall group":      fwgroups.Create(ctx, client, fwgroups.CreateOpts{Name: "group"}).Err,
		"firewall rule":       fwrules.Delete(ctx, client, absentNetworkID).Err,
		"tap mirror":          tapmirrors.Get(ctx, client, absentNetworkID).Err,
		"VPN endpoint group":  endpointgroups.Get(ctx, client, absentNetworkID).Err,
		"VPN IKE policy":      ikepolicies.Create(ctx, client, ikepolicies.CreateOpts{Name: "ike"}).Err,
		"VPN IPsec policy":    ipsecpolicies.Create(ctx, client, ipsecpolicies.CreateOpts{Name: "ipsec"}).Err,
		"VPN service":         services.Create(ctx, client, services.CreateOpts{RouterID: absentNetworkID}).Err,
		"VPN site connection": siteconnections.Get(ctx, client, absentNetworkID).Err,
	} {
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%s: %v", name, err)
	}
}

// Gophercloud offers list options for attributes that Neutron cannot filter by.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L95-L123
func TestGophercloudListOptionsNeutronRefuses(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	enabled := true
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "policy"}).Extract()
	require.NoError(t, err)
	floatingIP, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID,
	}).Extract()
	require.NoError(t, err)

	for _, test := range []struct {
		name  string
		pager pagination.Pager
		keys  []string
	}{
		{"address scope description", addressscopes.List(client, addressscopes.ListOpts{Description: "x"}),
			[]string{"description"}},
		{"address group addresses", addressgroups.List(client, addressgroups.ListOpts{Addresses: []string{"10.0.0.0/8"}}),
			[]string{"addresses"}},
		{"router state", routers.List(client, routers.ListOpts{Distributed: &enabled, Status: "ACTIVE"}),
			[]string{"distributed", "status"}},
		{"forwarding address", portforwarding.List(client,
			portforwarding.ListOpts{InternalIPAddress: "10.0.0.2"}, floatingIP.ID), []string{"internal_ip_address"}},
		{"forwarding port", portforwarding.List(client, portforwarding.ListOpts{InternalPort: "22"}, floatingIP.ID),
			[]string{"internal_port"}},
		{"bandwidth rule project", rules.ListBandwidthLimitRules(client, policy.ID,
			rules.BandwidthLimitRulesListOpts{TenantID: "x"}), []string{"tenant_id"}},
		{"DSCP rule tags", rules.ListDSCPMarkingRules(client, policy.ID, rules.DSCPMarkingRulesListOpts{Tags: "x"}),
			[]string{"tags"}},
		{"minimum bandwidth rule tags", rules.ListMinimumBandwidthRules(client, policy.ID,
			rules.MinimumBandwidthRulesListOpts{NotTagsAny: "x"}), []string{"not-tags-any"}},
		{"subnet DNS publishing", subnets.List(client, subnets.ListOpts{DNSPublishFixedIP: &enabled}),
			[]string{"dns_publish_fixed_ip"}},
		{"port DNS name", ports.List(client, dns.PortListOptsExt{
			ListOptsBuilder: ports.ListOpts{}, DNSName: "x",
		}), []string{"dns_name"}},
		{"RBAC tags", rbacpolicies.List(client, rbacpolicies.ListOpts{TagsAny: "x"}), []string{"tags-any"}},
	} {
		_, err := test.pager.AllPages(ctx)

		var refusal gophercloud.ErrUnexpectedResponseCode
		if assert.ErrorAs(t, err, &refusal, test.name) {
			assert.Equal(t, http.StatusBadRequest, refusal.Actual, "%s: %s", test.name, refusal.Body)
			for _, key := range test.keys {
				assert.Contains(t, string(refusal.Body), "'"+key+"'", test.name)
			}
			assert.Contains(t, string(refusal.Body), "is invalid attribute for filtering", test.name)
		}
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L164-L289
func TestGophercloudRequestAttributesNeutronRefuses(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	enabled, number := true, 12
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "network"}).Extract()
	require.NoError(t, err)
	segment, err := segments.Create(ctx, client, segments.CreateOpts{
		NetworkID: network.ID, NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 9,
	}).Extract()
	require.NoError(t, err)
	pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
		Name: "pool", Prefixes: []string{"10.80.0.0/24"},
	}).Extract()
	require.NoError(t, err)

	for _, test := range []struct {
		name    string
		err     error
		message string
	}{
		{"address group ID", addressgroups.Create(ctx, client, addressgroups.CreateOpts{
			ID: absentNetworkID, Addresses: []string{"10.0.0.0/8"},
		}).Err, "Attribute 'id' not allowed in POST"},
		{"segmentation ID", segments.Update(ctx, client, segment.ID,
			segments.UpdateOpts{SegmentationID: &number}).Err, "Cannot update read-only attribute segmentation_id"},
		{"pool project", subnetpools.Update(ctx, client, pool.ID,
			subnetpools.UpdateOpts{ProjectID: pool.ProjectID}).Err, "Cannot update read-only attribute tenant_id"},
		{"distributed router", routers.Create(ctx, client, routers.CreateOpts{Distributed: &enabled}).Err,
			"Unrecognized attribute(s) 'distributed'"},
		{"trusted port", ports.Create(ctx, client, portstrustedvif.PortCreateOptsExt{
			CreateOptsBuilder: ports.CreateOpts{NetworkID: network.ID}, PortTrustedVIF: &enabled,
		}).Err, "Unrecognized attribute(s) 'trusted'"},
		{"uplink status", ports.Create(ctx, client, ports.CreateOpts{
			NetworkID: network.ID, PropagateUplinkStatus: &enabled,
		}).Err, "Unrecognized attribute(s) 'propagate_uplink_status'"},
		{"VLAN transparency", networks.Update(ctx, client, network.ID, vlantransparent.UpdateOptsExt{
			UpdateOptsBuilder: networks.UpdateOpts{}, VLANTransparent: &enabled,
		}).Err, "Cannot update read-only attribute vlan_transparent"},
	} {
		var refusal gophercloud.ErrUnexpectedResponseCode
		if assert.ErrorAs(t, test.err, &refusal, test.name) {
			assert.Equal(t, http.StatusBadRequest, refusal.Actual, "%s: %s", test.name, refusal.Body)
			assert.JSONEq(t, neutronError("HTTPBadRequest", test.message), string(refusal.Body), test.name)
		}
	}
}

// Each list combines every filter that Gophercloud offers and Neutron accepts.
func TestGophercloudNetworkingOptionsSelectWhatTheyCreate(t *testing.T) {
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	yes, no := true, false
	const project, target = "another-project", "0f0e0d0c0b0a09080706050403020100"

	scopeOpts := addressscopes.CreateOpts{Name: "scope", ProjectID: project, TenantID: project, IPVersion: 6, Shared: true}
	scope, err := addressscopes.Create(ctx, client, scopeOpts).Extract()
	require.NoError(t, err)
	assert.Equal(t, addressscopes.AddressScope{
		ID: scope.ID, Name: "scope", ProjectID: project, TenantID: project, IPVersion: 6, Shared: true,
	}, *scope)
	pages, err := addressscopes.List(client, addressscopes.ListOpts{
		ID: scope.ID, Name: "scope", TenantID: project, ProjectID: project, IPVersion: 6, Shared: &yes,
		Limit: 1, SortKey: "ip_version", SortDir: "desc",
	}).AllPages(ctx)
	require.NoError(t, err)
	scopes, err := addressscopes.ExtractAddressScopes(pages)
	require.NoError(t, err)
	assert.Equal(t, []addressscopes.AddressScope{*scope}, scopes)

	group, err := addressgroups.Create(ctx, client, addressgroups.CreateOpts{
		Name: "group", Description: "d", ProjectID: project, Addresses: []string{"10.0.0.0/8", "2001:db8::/32"},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, project, group.ProjectID)
	assert.ElementsMatch(t, []string{"10.0.0.0/8", "2001:db8::/32"}, group.Addresses)
	pages, err = addressgroups.List(client, addressgroups.ListOpts{
		ID: group.ID, Name: "group", Description: "d", ProjectID: project, Limit: 1, SortKey: "description", SortDir: "asc",
	}).AllPages(ctx)
	require.NoError(t, err)
	groups, err := addressgroups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Equal(t, group.ID, groups[0].ID)

	pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
		Name: "pool", DefaultQuota: 512, ProjectID: project, TenantID: project, Prefixes: []string{"2001:db8::/32"},
		DefaultPrefixLen: 64, MinPrefixLen: 56, MaxPrefixLen: 80, AddressScopeID: scope.ID, Shared: true,
		Description: "d", IsDefault: true,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, 512, pool.DefaultQuota)
	assert.Equal(t, []int{64, 56, 80, 6}, []int{pool.DefaultPrefixLen, pool.MinPrefixLen, pool.MaxPrefixLen, pool.IPversion})
	assert.True(t, pool.Shared && pool.IsDefault)
	assert.Equal(t, []string{}, pool.Tags)
	pages, err = subnetpools.List(client, subnetpools.ListOpts{
		ID: pool.ID, Name: "pool", DefaultQuota: 512, TenantID: project, ProjectID: project, DefaultPrefixLen: 64,
		MinPrefixLen: 56, MaxPrefixLen: 80, AddressScopeID: scope.ID, IPVersion: 6, Shared: &yes, Description: "d",
		IsDefault: &yes, Limit: 1, SortKey: "default_quota", SortDir: "desc", NotTags: "a,b", NotTagsAny: "a,b",
		RevisionNumber: pool.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	pools, err := subnetpools.ExtractSubnetPools(pages)
	require.NoError(t, err)
	assert.Equal(t, []subnetpools.SubnetPool{*pool}, pools)
	stale, empty, zero := pool.RevisionNumber+1, "", 0
	refused := subnetpools.Update(ctx, client, pool.ID, subnetpools.UpdateOpts{Name: "x", RevisionNumber: &stale}).Err
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusPreconditionFailed), "%v", refused)
	pool, err = subnetpools.Update(ctx, client, pool.ID, subnetpools.UpdateOpts{
		Name: "renamed", DefaultQuota: &zero, Prefixes: []string{"2001:db8::/32", "2001:db9::/32"}, DefaultPrefixLen: 72,
		MinPrefixLen: 60, MaxPrefixLen: 90, Description: &empty, IsDefault: &no, RevisionNumber: &pool.RevisionNumber,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []int{0, 72, 60, 90}, []int{pool.DefaultQuota, pool.DefaultPrefixLen, pool.MinPrefixLen, pool.MaxPrefixLen})
	assert.Empty(t, pool.Description)
	assert.False(t, pool.IsDefault)
	assert.Equal(t, []string{"2001:db8::/31"}, pool.Prefixes)

	policy, err := policies.Create(ctx, client, policies.CreateOpts{
		Name: "policy", ProjectID: project, TenantID: project, Shared: true, Description: "d", IsDefault: true,
	}).Extract()
	require.NoError(t, err)
	policy, err = policies.Get(ctx, client, policy.ID).Extract()
	require.NoError(t, err)
	assert.True(t, policy.Shared && policy.IsDefault)
	pages, err = policies.List(client, policies.ListOpts{
		ID: policy.ID, TenantID: project, ProjectID: project, Name: "policy", Description: "d", IsDefault: &yes,
		Shared: &yes, Limit: 1, SortKey: "name", SortDir: "asc", NotTags: "a", NotTagsAny: "a",
		RevisionNumber: &policy.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedPolicies, err := policies.ExtractPolicies(pages)
	require.NoError(t, err)
	assert.Equal(t, []policies.Policy{*policy}, listedPolicies)
	stale = policy.RevisionNumber + 1
	refused = policies.Update(ctx, client, policy.ID, policies.UpdateOpts{Name: "x", RevisionNumber: &stale}).Err
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusPreconditionFailed), "%v", refused)

	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "network", ProjectID: project}).Extract()
	require.NoError(t, err)
	segment, err := segments.Create(ctx, client, segments.CreateOpts{
		Name: "segment", Description: "d", NetworkID: network.ID, NetworkType: "vlan", PhysicalNetwork: "public",
		SegmentationID: 9,
	}).Extract()
	require.NoError(t, err)
	pages, err = segments.List(client, segments.ListOpts{
		Name: "segment", Description: "d", NetworkID: network.ID, PhysicalNetwork: "public", NetworkType: "vlan",
		SegmentationID: 9, RevisionNumber: segment.RevisionNumber, SortKey: "segmentation_id", SortDir: "desc",
	}).AllPages(ctx)
	require.NoError(t, err)
	listedSegments, err := segments.ExtractSegments(pages)
	require.NoError(t, err)
	assert.Equal(t, []segments.Segment{*segment}, listedSegments)

	access, err := rbacpolicies.Create(ctx, client, rbacpolicies.CreateOpts{
		Action: rbacpolicies.ActionAccessShared, ObjectType: "network", TargetTenant: externalProjectID, ObjectID: network.ID,
	}).Extract()
	require.NoError(t, err)
	access, err = rbacpolicies.Update(ctx, client, access.ID, rbacpolicies.UpdateOpts{TargetTenant: target}).Extract()
	require.NoError(t, err)
	pages, err = rbacpolicies.List(client, rbacpolicies.ListOpts{
		TargetTenant: target, ObjectType: "network", ObjectID: network.ID, Action: rbacpolicies.ActionAccessShared,
		TenantID: access.TenantID, ProjectID: access.ProjectID, Limit: 1,
	}).AllPages(ctx)
	require.NoError(t, err)
	accesses, err := rbacpolicies.ExtractRBACPolicies(pages)
	require.NoError(t, err)
	assert.Equal(t, []rbacpolicies.RBACPolicy{*access}, accesses)

	parent, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID, ProjectID: project}).Extract()
	require.NoError(t, err)
	child, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID, ProjectID: project}).Extract()
	require.NoError(t, err)
	subport := trunks.Subport{SegmentationID: 7, SegmentationType: "vlan", PortID: child.ID}
	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{
		ProjectID: project, TenantID: project, PortID: parent.ID, Name: "trunk", Description: "d", AdminStateUp: &no,
		Subports: []trunks.Subport{subport},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []trunks.Subport{subport}, trunk.Subports)
	pages, err = trunks.List(client, trunks.ListOpts{
		AdminStateUp: &no, Description: "d", ID: trunk.ID, Name: "trunk", PortID: parent.ID, Status: trunk.Status,
		TenantID: project, ProjectID: project, SortKey: "port_id", SortDir: "asc", NotTags: "a", NotTagsAny: "a",
	}).AllPages(ctx)
	require.NoError(t, err)
	listedTrunks, err := trunks.ExtractTrunks(pages)
	require.NoError(t, err)
	assert.Equal(t, []trunks.Trunk{*trunk}, listedTrunks)
	stale = trunk.RevisionNumber + 1
	refused = trunks.Update(ctx, client, trunk.ID, trunks.UpdateOpts{Description: &empty, RevisionNumber: &stale}).Err
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusPreconditionFailed), "%v", refused)
	trunk, err = trunks.Update(ctx, client, trunk.ID, trunks.UpdateOpts{
		AdminStateUp: &yes, Name: &empty, Description: &empty, RevisionNumber: &trunk.RevisionNumber,
	}).Extract()
	require.NoError(t, err)
	assert.Empty(t, trunk.Name+trunk.Description)
	assert.True(t, trunk.AdminStateUp)

	pages, err = agents.List(client, agents.ListOpts{AgentType: "OVN Controller Gateway agent"}).AllPages(ctx)
	require.NoError(t, err)
	listedAgents, err := agents.ExtractAgents(pages)
	require.NoError(t, err)
	require.Len(t, listedAgents, 1)
	agent := listedAgents[0]
	pages, err = agents.List(client, agents.ListOpts{
		ID: agent.ID, AgentType: agent.AgentType, Alive: &yes, AvailabilityZone: agent.AvailabilityZone,
		Binary: agent.Binary, Host: agent.Host, Topic: agent.Topic, Limit: 1, SortKey: "host", SortDir: "asc",
	}).AllPages(ctx)
	require.NoError(t, err)
	listedAgents, err = agents.ExtractAgents(pages)
	require.NoError(t, err)
	require.Len(t, listedAgents, 1)
	assert.Equal(t, agent.ID, listedAgents[0].ID)

	pages, err = networkipavailabilities.List(client, networkipavailabilities.ListOpts{
		NetworkID: network.ID, NetworkName: "network", ProjectID: project, TenantID: project, IPVersion: "4",
	}).AllPages(ctx)
	require.NoError(t, err)
	availabilities, err := networkipavailabilities.ExtractNetworkIPAvailabilities(pages)
	require.NoError(t, err)
	assert.Empty(t, availabilities)
}

func TestGophercloudCoreOptionsSelectWhatTheyCreate(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	yes, no, empty := true, false, ""
	const project = "another-project"

	network, err := networks.Create(ctx, client, mtu.CreateOptsExt{MTU: 1400, CreateOptsBuilder: networks.CreateOpts{
		AdminStateUp: &no, Name: "network", Description: "d", Shared: &yes, TenantID: project, ProjectID: project,
		AvailabilityZoneHints: []string{"nova"},
	}}).Extract()
	require.NoError(t, err)
	network, err = networks.Get(ctx, client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{"nova"}, network.AvailabilityZoneHints)
	pages, err := networks.List(client, mtu.ListOptsExt{MTU: 1400, ListOptsBuilder: networks.ListOpts{
		Status: network.Status, Name: "network", Description: "d", AdminStateUp: &no, TenantID: project,
		ProjectID: project, Shared: &yes, ID: network.ID, Limit: 1, SortKey: "mtu", SortDir: "desc", NotTags: "a",
		NotTagsAny: "a", RevisionNumber: &network.RevisionNumber,
	}}).AllPages(ctx)
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, []networks.Network{*network}, listedNetworks)

	gateway := "2001:db8::1"
	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8::/64", Name: "subnet", Description: "d", TenantID: project,
		ProjectID: project, GatewayIP: &gateway, IPVersion: gophercloud.IPv6, EnableDHCP: &yes,
		AllocationPools: []subnets.AllocationPool{{Start: "2001:db8::10", End: "2001:db8::20"}},
		DNSNameservers:  []string{"2001:db8::53"}, DNSPublishFixedIP: &yes, ServiceTypes: []string{"compute:nova"},
		HostRoutes:      []subnets.HostRoute{{DestinationCIDR: "2001:db9::/64", NextHop: "2001:db8::2"}},
		IPv6AddressMode: "dhcpv6-stateful", IPv6RAMode: "dhcpv6-stateful",
	}).Extract()
	require.NoError(t, err)
	assert.True(t, subnet.EnableDHCP && subnet.DNSPublishFixedIP)
	assert.Equal(t, []string{"compute:nova"}, subnet.ServiceTypes)
	pages, err = subnets.List(client, subnets.ListOpts{
		Name: "subnet", Description: "d", EnableDHCP: &yes, NetworkID: network.ID, TenantID: project, ProjectID: project,
		IPVersion: 6, GatewayIP: gateway, CIDR: "2001:db8::/64", IPv6AddressMode: "dhcpv6-stateful",
		IPv6RAMode: "dhcpv6-stateful", ID: subnet.ID, Limit: 1, SortKey: "cidr", SortDir: "asc", NotTags: "a",
		NotTagsAny: "a", RevisionNumber: &subnet.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	assert.Equal(t, []subnets.Subnet{*subnet}, listedSubnets)
	subnet, err = subnets.Update(ctx, client, subnet.ID, subnets.UpdateOpts{
		Name: &empty, Description: &empty, GatewayIP: &empty, DNSNameservers: &[]string{}, DNSPublishFixedIP: &no,
		ServiceTypes: &[]string{}, HostRoutes: &[]subnets.HostRoute{}, RevisionNumber: &subnet.RevisionNumber,
	}).Extract()
	require.NoError(t, err)
	assert.Empty(t, subnet.Name+subnet.Description+subnet.GatewayIP)
	assert.Empty(t, subnet.DNSNameservers)
	assert.Empty(t, subnet.HostRoutes)
	assert.Empty(t, subnet.ServiceTypes)

	group, err := secgroups.Create(ctx, client, secgroups.CreateOpts{
		Name: "group", TenantID: project, ProjectID: project, Description: "d", Stateful: &no,
	}).Extract()
	require.NoError(t, err)
	rule, err := secrules.Create(ctx, client, secrules.CreateOpts{
		Direction: secrules.DirIngress, Description: "d", EtherType: secrules.EtherType6, SecGroupID: group.ID,
		PortRangeMin: 22, PortRangeMax: 23, Protocol: secrules.ProtocolTCP, RemoteIPPrefix: "2001:db8::/64",
		ProjectID: project,
	}).Extract()
	require.NoError(t, err)
	pages, err = secrules.List(client, secrules.ListOpts{
		Direction: "ingress", EtherType: "IPv6", ID: rule.ID, Description: "d", PortRangeMax: 23, PortRangeMin: 22,
		Protocol: "tcp", RemoteIPPrefix: "2001:db8::/64", SecGroupID: group.ID, TenantID: project, ProjectID: project,
		Limit: 1, SortKey: "protocol", SortDir: "desc", RevisionNumber: &rule.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedRules, err := secrules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Equal(t, []secrules.SecGroupRule{*rule}, listedRules)
	group, err = secgroups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	pages, err = secgroups.List(client, secgroups.ListOpts{
		ID: group.ID, Name: "group", Description: "d", Stateful: &no, TenantID: project, ProjectID: project, Limit: 1,
		SortKey: "name", SortDir: "asc", NotTags: "a", NotTagsAny: "a", RevisionNumber: &group.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedGroups, err := secgroups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, listedGroups, 1)
	assert.Equal(t, group.ID, listedGroups[0].ID)

	port, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: network.ID, Name: "port", Description: "d", AdminStateUp: &no, MACAddress: "FA:16:3E:00:00:01",
		FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: "2001:db8::15"}}, DeviceID: "device",
		DeviceOwner: "compute:nova", TenantID: project, ProjectID: project, SecurityGroups: &[]string{group.ID},
		AllowedAddressPairs: []ports.AddressPair{{IPAddress: "2001:db8::16"}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.AddressPair{{IPAddress: "2001:db8::16", MACAddress: "fa:16:3e:00:00:01"}},
		port.AllowedAddressPairs)
	pages, err = ports.List(client, ports.ListOpts{
		Status: port.Status, Name: "port", Description: "d", AdminStateUp: &no, NetworkID: network.ID,
		TenantID: project, ProjectID: project, DeviceOwner: "compute:nova", MACAddress: "fa:16:3e:00:00:01", ID: port.ID,
		DeviceID: "device", Limit: 1, SortKey: "mac_address", SortDir: "asc", NotTags: "a", NotTagsAny: "a",
		RevisionNumber: &port.RevisionNumber, SecurityGroups: []string{group.ID},
		FixedIPs: []ports.FixedIPOpts{{IPAddress: "2001:db8::15", SubnetID: subnet.ID}, {IPAddressSubstr: "db8"}},
	}).AllPages(ctx)
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*port}, listedPorts)
	port, err = ports.Update(ctx, client, port.ID, ports.UpdateOpts{
		Name: &empty, Description: &empty, AdminStateUp: &yes, FixedIPs: []ports.IP{}, DeviceID: &empty,
		DeviceOwner: &empty, SecurityGroups: &[]string{}, AllowedAddressPairs: &[]ports.AddressPair{},
		RevisionNumber: &port.RevisionNumber,
	}).Extract()
	require.NoError(t, err)
	assert.Empty(t, port.Name+port.Description+port.DeviceID+port.DeviceOwner)
	assert.Equal(t, []string{}, port.SecurityGroups)
	assert.Equal(t, []ports.IP{}, port.FixedIPs)
	assert.Equal(t, []ports.AddressPair{}, port.AllowedAddressPairs)

	router, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "router", Description: "d", AdminStateUp: &no, TenantID: project, ProjectID: project,
		GatewayInfo: &routers.GatewayInfo{NetworkID: externalNetworkID, EnableSNAT: &no},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, &no, router.GatewayInfo.EnableSNAT)
	pages, err = routers.List(client, routers.ListOpts{
		ID: router.ID, Name: "router", Description: "d", AdminStateUp: &no, TenantID: project, ProjectID: project,
		Limit: 1, SortKey: "status", SortDir: "asc", NotTags: "a", NotTagsAny: "a", RevisionNumber: &router.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedRouters, err := routers.ExtractRouters(pages)
	require.NoError(t, err)
	assert.Equal(t, []routers.Router{*router}, listedRouters)

	address, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		Description: "d", FloatingNetworkID: externalNetworkID, SubnetID: externalSubnetID, TenantID: project, ProjectID: project,
	}).Extract()
	require.NoError(t, err)
	pages, err = floatingips.List(client, floatingips.ListOpts{
		ID: address.ID, Description: "d", FloatingNetworkID: externalNetworkID, FloatingIP: address.FloatingIP,
		TenantID: project, ProjectID: project, Limit: 1, SortKey: "floating_ip_address", SortDir: "asc",
		Status: address.Status, NotTags: "a", NotTagsAny: "a", RevisionNumber: &address.RevisionNumber,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedAddresses, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)
	assert.Equal(t, []floatingips.FloatingIP{*address}, listedAddresses)
}
