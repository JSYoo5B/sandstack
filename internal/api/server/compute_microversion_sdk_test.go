package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type describedServerOpts struct {
	servers.CreateOptsBuilder
	Description string
}

func (opts describedServerOpts) ToServerCreateMap() (map[string]any, error) {
	body, err := opts.CreateOptsBuilder.ToServerCreateMap()
	if err != nil {
		return nil, err
	}
	body["server"].(map[string]any)["description"] = opts.Description
	return body, nil
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L436-L602
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/keypairs/requests.go#L68-L115
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/apiversions/requests.go#L10-L25
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L716-L726
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L35-L101
func TestGophercloudUsesComputeMicroversions(t *testing.T) {
	for _, microversion := range []string{"2.19", "latest"} {
		t.Run(microversion, func(t *testing.T) {
			instance := startServer(t, "")
			clients := newBootClients(t, instance)
			prepareBootNetwork(t, clients.network)
			compute := clients.compute
			compute.Microversion = microversion

			pages, err := apiversions.List(compute).AllPages(t.Context())
			require.NoError(t, err)
			versions, err := apiversions.ExtractAPIVersions(pages)
			require.NoError(t, err)
			created, err := servers.Create(t.Context(), compute, describedServerOpts{
				CreateOptsBuilder: servers.CreateOpts{Name: "described", ImageRef: fixtureImageID, FlavorRef: "1"},
				Description:       "web tier",
			}, nil).Extract()
			require.NoError(t, err)
			waitForServer(t, compute, created.ID, "ACTIVE")
			var described struct {
				Name        string  `json:"name"`
				Description *string `json:"description"`
				Locked      *bool   `json:"locked"`
			}
			require.NoError(t, servers.Get(t.Context(), compute, created.ID).ExtractInto(&described))
			pair, err := keypairs.Create(t.Context(), compute, keypairs.CreateOpts{
				Name: "typed", Type: "ssh", PublicKey: novaImportedKey,
			}).Extract()
			require.NoError(t, err)
			listed, err := keypairs.List(compute, nil).AllPages(t.Context())
			require.NoError(t, err)
			pairs, err := keypairs.ExtractKeyPairs(listed)
			require.NoError(t, err)

			require.Len(t, versions, 1)
			assert.Equal(t, "2.20", versions[0].Version)
			assert.Equal(t, "2.1", versions[0].MinVersion)
			assert.Equal(t, "described", described.Name)
			require.NotNil(t, described.Description)
			assert.Equal(t, "web tier", *described.Description)
			require.NotNil(t, described.Locked)
			assert.False(t, *described.Locked)
			assert.Equal(t, "ssh", pair.Type)
			assert.Equal(t, novaImportedFingerprint, pair.Fingerprint)
			require.Len(t, pairs, 1)
			assert.Equal(t, "ssh", pairs[0].Type)
			require.NoError(t, keypairs.Delete(t.Context(), compute, "typed", nil).ExtractErr())
		})
	}
}
