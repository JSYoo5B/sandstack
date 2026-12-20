package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/provider"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func providerAttributes(t *testing.T, body []byte, resource string) map[string]any {
	t.Helper()
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
	attributes := map[string]any{}
	for _, key := range []string{"provider:network_type", "provider:physical_network", "provider:segmentation_id"} {
		if value, ok := envelope[resource][key]; ok {
			attributes[key] = value
		}
	}
	return attributes
}

func listedProviderAttributes(t *testing.T, body []byte) map[string]map[string]any {
	t.Helper()
	var listed struct {
		Networks []map[string]any `json:"networks"`
	}
	require.NoError(t, json.Unmarshal(body, &listed), "%s", body)
	attributes := map[string]map[string]any{}
	for _, network := range listed.Networks {
		values := map[string]any{}
		for key, value := range network {
			if strings.HasPrefix(key, "provider:") {
				values[key] = value
			}
		}
		attributes[network["id"].(string)] = values
	}
	return attributes
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/provider_net.py#L63-L85
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L229-L264
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L164-L181
func TestNetworkProviderAttributesAreAdminOnlyWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	createStatus, created := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"name":"member"}}`, owner.Token())
	require.Equal(t, http.StatusCreated, createStatus, "%s", created)
	adminCreateStatus, adminCreated := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"name":"admin"}}`, admin)
	require.Equal(t, http.StatusCreated, adminCreateStatus, "%s", adminCreated)
	var memberNetwork struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(created, &memberNetwork))
	path := networksPath + "/" + memberNetwork.Network.ID

	_, memberShow := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, memberUpdate := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"name":"renamed"}}`, owner.Token())
	_, memberList := networkPolicySend(t, instance, http.MethodGet, networksPath, "", owner.Token())
	_, adminShow := networkPolicySend(t, instance, http.MethodGet, path, "", admin)
	_, adminUpdate := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"description":"by admin"}}`, admin)
	_, adminExternal := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"/"+externalNetworkID, "", admin)
	_, adminList := networkPolicySend(t, instance, http.MethodGet, networksPath, "", admin)

	assert.Empty(t, providerAttributes(t, created, "network"))
	assert.Empty(t, providerAttributes(t, memberShow, "network"))
	assert.Empty(t, providerAttributes(t, memberUpdate, "network"))
	for id, attributes := range listedProviderAttributes(t, memberList) {
		assert.Empty(t, attributes, id)
	}
	tenant := map[string]any{
		"provider:network_type": "geneve", "provider:physical_network": nil, "provider:segmentation_id": float64(2),
	}
	assert.Equal(t, map[string]any{
		"provider:network_type": "geneve", "provider:physical_network": nil, "provider:segmentation_id": float64(3),
	}, providerAttributes(t, adminCreated, "network"))
	assert.Equal(t, tenant, providerAttributes(t, adminShow, "network"))
	assert.Equal(t, tenant, providerAttributes(t, adminUpdate, "network"))
	external := map[string]any{
		"provider:network_type": "flat", "provider:physical_network": "public", "provider:segmentation_id": nil,
	}
	assert.Equal(t, external, providerAttributes(t, adminExternal, "network"))
	listed := listedProviderAttributes(t, adminList)
	assert.Equal(t, map[string]any{
		"provider:network_type": "geneve", "provider:physical_network": nil, "provider:segmentation_id": float64(1),
	}, listed[fixtureNetworkID])
	assert.Equal(t, tenant, listed[memberNetwork.Network.ID])
	assert.Equal(t, external, listed[externalNetworkID])
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/provider/results.go
func TestGophercloudReadsAdminProviderAttributes(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	type providerNetwork struct {
		networks.Network
		provider.NetworkProviderExt
	}

	var memberView, adminView, externalView providerNetwork
	require.NoError(t, networks.Get(ctx, member, fixtureNetworkID).ExtractInto(&memberView))
	require.NoError(t, networks.Get(ctx, admin, fixtureNetworkID).ExtractInto(&adminView))
	require.NoError(t, networks.Get(ctx, admin, externalNetworkID).ExtractInto(&externalView))

	assert.Equal(t, provider.NetworkProviderExt{}, memberView.NetworkProviderExt)
	assert.Equal(t, provider.NetworkProviderExt{NetworkType: "geneve", SegmentationID: "1"},
		adminView.NetworkProviderExt)
	assert.Equal(t, provider.NetworkProviderExt{NetworkType: "flat", PhysicalNetwork: "public"},
		externalView.NetworkProviderExt)
}
