package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func TestNetworkMTUFollowsSegmentMaximum(t *testing.T) {
	_, service := newPortFixture()
	flatType, vlanType, localType, public, tag := "flat", "vlan", "local", "public", 100

	geneve, geneveErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{MTU: 1400})
	tooBig, tooBigErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{MTU: 1443})
	flat, flatErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{
		MTU: 1500, Provider: app.ProviderRequest{NetworkType: &flatType, PhysicalNetwork: &public},
	})
	_, vlanErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{
		MTU:      1501,
		Provider: app.ProviderRequest{NetworkType: &vlanType, PhysicalNetwork: &public, SegmentationID: &tag},
	})
	local, localErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{
		MTU: 1, Provider: app.ProviderRequest{NetworkType: &localType},
	})
	derived, derivedErr := service.CreateNetworkWithRequest("owner", app.NetworkCreate{})

	require.NoError(t, geneveErr)
	require.NoError(t, flatErr)
	require.NoError(t, localErr)
	require.NoError(t, derivedErr)
	assert.Equal(t, 1400, geneve.MTU())
	assert.Equal(t, 1500, flat.MTU())
	assert.Equal(t, 1, local.MTU())
	assert.Equal(t, 1442, derived.MTU())
	assert.Empty(t, tooBig.ID)
	var tooBigError *app.MTUTooBigError
	require.ErrorAs(t, tooBigErr, &tooBigError)
	assert.Equal(t, 1442, tooBigError.Maximum)
	require.ErrorAs(t, vlanErr, &tooBigError)
	assert.Equal(t, 1500, tooBigError.Maximum)
}

func TestNetworkMTUUpdateRevisesOnlyOnChange(t *testing.T) {
	seed, service := newPortFixture()
	lowered, smaller := 1400, 0
	unchanged := 1442
	tooBig := 1443

	sameRevision, sameErr := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{MTU: &unchanged})
	updated, updateErr := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{MTU: &lowered})
	_, tooBigErr := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{MTU: &tooBig})
	reset, resetErr := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{MTU: &smaller})

	require.NoError(t, sameErr)
	require.NoError(t, updateErr)
	require.NoError(t, resetErr)
	assert.Equal(t, seed.RevisionNumber, sameRevision.RevisionNumber)
	assert.Equal(t, 1400, updated.MTU())
	assert.Equal(t, seed.RevisionNumber+1, updated.RevisionNumber)
	var tooBigError *app.MTUTooBigError
	require.ErrorAs(t, tooBigErr, &tooBigError)
	assert.Equal(t, "Requested MTU is too big, maximum is 1442", tooBigErr.Error())
	assert.Equal(t, 1442, reset.MTU())
	assert.Equal(t, updated.RevisionNumber+1, reset.RevisionNumber)
}

func TestNetworkMTUUpdateRespectsSubnetMinimum(t *testing.T) {
	_, service := newPortFixture()
	attached, err := service.CreateNetworkWithRequest("owner", app.NetworkCreate{})
	require.NoError(t, err)
	empty, err := service.CreateNetworkWithRequest("owner", app.NetworkCreate{})
	require.NoError(t, err)
	_, err = service.CreateSubnet("owner", attached.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.30.0.0/24"), IPVersion: 4,
	})
	require.NoError(t, err)
	tiny, ipv4Minimum := 67, 68

	_, tinyErr := service.Update("owner", attached.ID, app.NetworkUpdate{MTU: &tiny})
	minimum, minimumErr := service.Update("owner", attached.ID, app.NetworkUpdate{MTU: &ipv4Minimum})
	unattached, unattachedErr := service.Update("owner", empty.ID, app.NetworkUpdate{MTU: &tiny})

	var conflict *app.MTUSubnetConflictError
	require.ErrorAs(t, tinyErr, &conflict)
	assert.Equal(t, app.MTUSubnetConflictError{NetworkID: attached.ID, Minimum: 68}, *conflict)
	require.NoError(t, minimumErr)
	assert.Equal(t, 68, minimum.MTU())
	require.NoError(t, unattachedErr)
	assert.Equal(t, 67, unattached.MTU())
}
