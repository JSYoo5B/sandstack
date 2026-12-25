package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/extradhcpopts"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsbinding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/provider"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/tree/v2.15.0/openstack/networking/v2
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/revisions/revision_plugin.py
func TestGophercloudUpdatesHonorTheRevision(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "a"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: 4, CIDR: "192.0.2.0/24",
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)
	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{PortID: port.ID}).Extract()
	require.NoError(t, err)
	router, err := routers.Create(ctx, client, routers.CreateOpts{Name: "a"}).Extract()
	require.NoError(t, err)
	address, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "a"}).Extract()
	require.NoError(t, err)
	pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
		Name: "a", Prefixes: []string{"10.0.0.0/16"},
	}).Extract()
	require.NoError(t, err)
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "a"}).Extract()
	require.NoError(t, err)
	name := "b"

	for _, test := range []struct {
		kind   string
		read   func() (int, error)
		update func(revision int) (int, string, error)
	}{
		{"network", func() (int, error) {
			found, err := networks.Get(ctx, client, network.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := networks.Update(ctx, client, network.ID,
				networks.UpdateOpts{Name: &name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"subnet", func() (int, error) {
			found, err := subnets.Get(ctx, client, subnet.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := subnets.Update(ctx, client, subnet.ID,
				subnets.UpdateOpts{Name: &name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"port", func() (int, error) {
			found, err := ports.Get(ctx, client, port.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := ports.Update(ctx, client, port.ID,
				ports.UpdateOpts{Name: &name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"trunk", func() (int, error) {
			found, err := trunks.Get(ctx, client, trunk.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := trunks.Update(ctx, client, trunk.ID,
				trunks.UpdateOpts{Name: &name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"router", func() (int, error) {
			found, err := routers.Get(ctx, client, router.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := routers.Update(ctx, client, router.ID,
				routers.UpdateOpts{Name: name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"floating IP", func() (int, error) {
			found, err := floatingips.Get(ctx, client, address.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := floatingips.Update(ctx, client, address.ID,
				floatingips.UpdateOpts{Description: &name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Description, nil
		}},
		{"security group", func() (int, error) {
			found, err := groups.Get(ctx, client, group.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := groups.Update(ctx, client, group.ID,
				groups.UpdateOpts{Name: name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"subnet pool", func() (int, error) {
			found, err := subnetpools.Get(ctx, client, pool.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := subnetpools.Update(ctx, client, pool.ID,
				subnetpools.UpdateOpts{Name: name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
		{"QoS policy", func() (int, error) {
			found, err := policies.Get(ctx, client, policy.ID).Extract()
			return found.RevisionNumber, err
		}, func(revision int) (int, string, error) {
			changed, err := policies.Update(ctx, client, policy.ID,
				policies.UpdateOpts{Name: name, RevisionNumber: &revision}).Extract()
			if err != nil {
				return 0, "", err
			}
			return changed.RevisionNumber, changed.Name, nil
		}},
	} {
		t.Run(test.kind, func(t *testing.T) {
			before, err := test.read()
			require.NoError(t, err)

			_, _, stale := test.update(before + 1)
			unchanged, err := test.read()
			require.NoError(t, err)
			revision, written, err := test.update(before)
			require.NoError(t, err)

			assert.True(t, gophercloud.ResponseCodeIs(stale, http.StatusPreconditionFailed), "%v", stale)
			assert.Equal(t, before, unchanged)
			assert.Equal(t, before+1, revision)
			assert.Equal(t, name, written)
		})
	}
}

// https://github.com/gophercloud/gophercloud/tree/v2.15.0/openstack/networking/v2/extensions
func TestGophercloudExtensionOptionsRoundTrip(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	service := adminNetworkClient(t, instance.URL,
		computeRoleToken(t, instance, tokenProjectID(t, authenticate(t, instance)), "service"))
	network, err := networks.Create(ctx, client, provider.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "a"},
		Segments: []provider.Segment{
			{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 7},
			{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 8},
		},
	}).Extract()
	require.NoError(t, err)

	t.Run("provider segments", func(t *testing.T) {
		var found, created provider.NetworkProviderExt
		require.NoError(t, networks.Get(ctx, client, network.ID).ExtractInto(&found))
		single := networks.Create(ctx, client, provider.CreateOptsExt{
			CreateOptsBuilder: networks.CreateOpts{Name: "b"},
			Segments:          []provider.Segment{{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 9}},
		})
		require.NoError(t, single.ExtractInto(&created))
		plain, err := single.Extract()
		require.NoError(t, err)
		var updated provider.NetworkProviderExt
		require.NoError(t, networks.Update(ctx, client, plain.ID, provider.UpdateOptsExt{
			UpdateOptsBuilder: networks.UpdateOpts{},
			Segments:          &[]provider.Segment{{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 10}},
		}).ExtractInto(&updated))

		assert.ElementsMatch(t, []provider.Segment{
			{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 7},
			{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 8},
		}, found.Segments)
		assert.Equal(t, provider.NetworkProviderExt{
			NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: "9",
		}, created)
		assert.Equal(t, created, updated)
	})

	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: 4, CIDR: "192.0.2.0/24",
	}).Extract()
	require.NoError(t, err)

	t.Run("port binding and DHCP options", func(t *testing.T) {
		type portView struct {
			ports.Port
			portsbinding.PortsBindingExt
			extradhcpopts.ExtraDHCPOptsExt
		}
		var created, updated, read portView
		require.NoError(t, ports.Create(ctx, service, extradhcpopts.CreateOptsExt{
			CreateOptsBuilder: portsbinding.CreateOptsExt{
				CreateOptsBuilder: ports.CreateOpts{NetworkID: fixtureNetworkID},
				HostID:            "sandstack", VNICType: "direct", Profile: map[string]any{"pci_slot": "0000:03:10.1"},
			},
			ExtraDHCPOpts: []extradhcpopts.CreateExtraDHCPOpt{
				{OptName: "mtu", OptValue: "1400"},
				{OptName: "dns-server", OptValue: "2001:db8::1", IPVersion: gophercloud.IPv6},
			},
		}).ExtractInto(&created))
		host, value := "", "1300"
		unbound, err := ports.Update(ctx, service, created.ID, portsbinding.UpdateOptsExt{
			UpdateOptsBuilder: ports.UpdateOpts{}, HostID: &host,
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, ports.Update(ctx, service, created.ID, extradhcpopts.UpdateOptsExt{
			UpdateOptsBuilder: portsbinding.UpdateOptsExt{
				UpdateOptsBuilder: ports.UpdateOpts{RevisionNumber: &unbound.RevisionNumber},
				HostID:            &host, VNICType: "normal", Profile: map[string]any{},
			},
			ExtraDHCPOpts: []extradhcpopts.UpdateExtraDHCPOpt{
				{OptName: "mtu", OptValue: &value},
				{OptName: "dns-server", IPVersion: gophercloud.IPv6},
			},
		}).ExtractInto(&updated))
		require.NoError(t, ports.Get(ctx, service, created.ID).ExtractInto(&read))

		assert.Equal(t, "sandstack", created.HostID)
		assert.Equal(t, "direct", created.VNICType)
		assert.Equal(t, map[string]any{"pci_slot": "0000:03:10.1"}, created.Profile)
		assert.ElementsMatch(t, []extradhcpopts.ExtraDHCPOpt{
			{OptName: "mtu", OptValue: "1400", IPVersion: 4},
			{OptName: "dns-server", OptValue: "2001:db8::1", IPVersion: 6},
		}, created.ExtraDHCPOpts)
		assert.Equal(t, portsbinding.PortsBindingExt{
			VIFType: "unbound", VNICType: "normal", VIFDetails: map[string]any{}, Profile: map[string]any{},
		}, updated.PortsBindingExt)
		assert.Equal(t, []extradhcpopts.ExtraDHCPOpt{
			{OptName: "mtu", OptValue: "1300", IPVersion: 4},
		}, updated.ExtraDHCPOpts)
		assert.Equal(t, updated.PortsBindingExt, read.PortsBindingExt)
		assert.Equal(t, updated.ExtraDHCPOpts, read.ExtraDHCPOpts)
	})

	router, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "a", GatewayInfo: &routers.GatewayInfo{NetworkID: externalNetworkID},
	}).Extract()
	require.NoError(t, err)
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "a"}).Extract()
	require.NoError(t, err)

	t.Run("QoS rules", func(t *testing.T) {
		limit, err := rules.CreateBandwidthLimitRule(ctx, client, policy.ID, rules.CreateBandwidthLimitRuleOpts{
			MaxKBps: 3000, MaxBurstKBps: 300, Direction: "ingress",
		}).ExtractBandwidthLimitRule()
		require.NoError(t, err)
		mark, err := rules.CreateDSCPMarkingRule(ctx, client, policy.ID, rules.CreateDSCPMarkingRuleOpts{
			DSCPMark: 26,
		}).ExtractDSCPMarkingRule()
		require.NoError(t, err)
		floor, err := rules.CreateMinimumBandwidthRule(ctx, client, policy.ID, rules.CreateMinimumBandwidthRuleOpts{
			MinKBps: 1000, Direction: "ingress",
		}).ExtractMinimumBandwidthRule()
		require.NoError(t, err)
		zero, one := 0, 1
		changedLimit, err := rules.UpdateBandwidthLimitRule(ctx, client, policy.ID, limit.ID,
			rules.UpdateBandwidthLimitRuleOpts{MaxKBps: &one, MaxBurstKBps: &zero, Direction: "egress"},
		).ExtractBandwidthLimitRule()
		require.NoError(t, err)
		changedMark, err := rules.UpdateDSCPMarkingRule(ctx, client, policy.ID, mark.ID,
			rules.UpdateDSCPMarkingRuleOpts{DSCPMark: &zero}).ExtractDSCPMarkingRule()
		require.NoError(t, err)
		changedFloor, err := rules.UpdateMinimumBandwidthRule(ctx, client, policy.ID, floor.ID,
			rules.UpdateMinimumBandwidthRuleOpts{MinKBps: &zero}).ExtractMinimumBandwidthRule()
		require.NoError(t, err)
		read, err := policies.Get(ctx, client, policy.ID).Extract()
		require.NoError(t, err)

		assert.Equal(t, &rules.BandwidthLimitRule{
			ID: limit.ID, MaxKBps: 3000, MaxBurstKBps: 300, Direction: "ingress",
		}, limit)
		assert.Equal(t, &rules.BandwidthLimitRule{ID: limit.ID, MaxKBps: 1, Direction: "egress"}, changedLimit)
		assert.Equal(t, &rules.DSCPMarkingRule{ID: mark.ID}, changedMark)
		assert.Equal(t, &rules.MinimumBandwidthRule{ID: floor.ID, Direction: "ingress"}, changedFloor)
		assert.Len(t, read.Rules, 3)
	})

	t.Run("tags", func(t *testing.T) {
		for collection, id := range map[string]string{
			"networks": network.ID, "subnets": subnet.ID, "routers": router.ID, "qos/policies": policy.ID,
		} {
			replaced, err := attributestags.ReplaceAll(ctx, client, collection, id,
				attributestags.ReplaceAllOpts{Tags: []string{"blue", "red"}}).Extract()
			require.NoError(t, err, collection)
			require.NoError(t, attributestags.Add(ctx, client, collection, id, "a b").ExtractErr(), collection)
			confirmed, err := attributestags.Confirm(ctx, client, collection, id, "a b").Extract()
			require.NoError(t, err, collection)
			require.NoError(t, attributestags.Delete(ctx, client, collection, id, "red").ExtractErr(), collection)
			absent, err := attributestags.Confirm(ctx, client, collection, id, "red").Extract()
			require.NoError(t, err, collection)
			left, err := attributestags.List(ctx, client, collection, id).Extract()
			require.NoError(t, err, collection)
			require.NoError(t, attributestags.DeleteAll(ctx, client, collection, id).ExtractErr(), collection)
			empty, err := attributestags.List(ctx, client, collection, id).Extract()
			require.NoError(t, err, collection)

			assert.ElementsMatch(t, []string{"blue", "red"}, replaced, collection)
			assert.True(t, confirmed, collection)
			assert.False(t, absent, collection)
			assert.ElementsMatch(t, []string{"blue", "a b"}, left, collection)
			assert.Empty(t, empty, collection)
		}
	})

	t.Run("quotas", func(t *testing.T) {
		const project = "another-project"
		limits := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, -1}
		want := &quotas.Quota{
			FloatingIP: 1, Network: 2, Port: 3, RBACPolicy: 4, Router: 5, SecurityGroup: 6,
			SecurityGroupRule: 7, Subnet: 8, SubnetPool: 9, Trunk: -1,
		}
		initial, err := quotas.Get(ctx, client, project).Extract()
		require.NoError(t, err)
		changed, err := quotas.Update(ctx, client, project, quotas.UpdateOpts{
			FloatingIP: &limits[0], Network: &limits[1], Port: &limits[2], RBACPolicy: &limits[3],
			Router: &limits[4], SecurityGroup: &limits[5], SecurityGroupRule: &limits[6], Subnet: &limits[7],
			SubnetPool: &limits[8], Trunk: &limits[9],
		}).Extract()
		require.NoError(t, err)
		read, err := quotas.Get(ctx, client, project).Extract()
		require.NoError(t, err)
		detail, err := quotas.GetDetail(ctx, client, project).Extract()
		require.NoError(t, err)
		require.NoError(t, quotas.Delete(ctx, client, project).ExtractErr())
		reset, err := quotas.Get(ctx, client, project).Extract()
		require.NoError(t, err)

		assert.Equal(t, want, changed)
		assert.Equal(t, want, read)
		assert.Equal(t, quotas.QuotaDetail{Limit: 2}, detail.Network)
		assert.Equal(t, quotas.QuotaDetail{Limit: -1}, detail.Trunk)
		assert.Equal(t, initial, reset)
	})

	t.Run("schedulers", func(t *testing.T) {
		agentID := func(kind string) string {
			pages, err := agents.List(client, agents.ListOpts{AgentType: kind}).AllPages(ctx)
			require.NoError(t, err)
			found, err := agents.ExtractAgents(pages)
			require.NoError(t, err)
			require.Len(t, found, 1)
			return found[0].ID
		}
		dhcp, l3 := agentID("DHCP agent"), agentID("OVN Controller Gateway agent")
		hosted := func() []string {
			listed, err := agents.ListDHCPNetworks(ctx, client, dhcp).Extract()
			require.NoError(t, err)
			var ids []string
			for _, item := range listed {
				ids = append(ids, item.ID)
			}
			return ids
		}

		require.Contains(t, hosted(), network.ID)
		require.NoError(t, agents.RemoveDHCPNetwork(ctx, client, dhcp, network.ID).ExtractErr())
		removed := hosted()
		require.NoError(t, agents.ScheduleDHCPNetwork(ctx, client, dhcp,
			agents.ScheduleDHCPNetworkOpts{NetworkID: network.ID}).ExtractErr())
		scheduled := hosted()
		routed := func() []string {
			listed, err := agents.ListL3Routers(ctx, client, l3).Extract()
			require.NoError(t, err)
			var ids []string
			for _, item := range listed {
				ids = append(ids, item.ID)
			}
			return ids
		}
		require.Contains(t, routed(), router.ID)
		require.NoError(t, agents.RemoveL3Router(ctx, client, l3, router.ID).ExtractErr())
		withdrawn := routed()
		require.NoError(t, agents.ScheduleL3Router(ctx, client, l3,
			agents.ScheduleL3RouterOpts{RouterID: router.ID}).ExtractErr())
		restored := routed()

		assert.NotContains(t, removed, network.ID)
		assert.Contains(t, scheduled, network.ID)
		assert.NotContains(t, withdrawn, router.ID)
		assert.Contains(t, restored, router.ID)
	})
}
