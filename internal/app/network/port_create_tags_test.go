package network_test

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestCreatePortStoresTagsWithoutExposingSlices(t *testing.T) {
	seed, service := newPortFixture()
	tags := []string{"red", "blue"}

	created, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{
		Name: "tagged", AdminDown: true, Tags: tags,
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"red", "blue"}, tags)
	assert.Equal(t, []string{"blue", "red"}, created.Tags)
	assert.Equal(t, "tagged", created.Name)
	assert.True(t, created.AdminDown)
	tags[0] = "changed input"
	created.Tags[0] = "changed result"
	read, err := service.GetPort(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"blue", "red"}, read.Tags)
	read.Tags[0] = "changed detail"

	listed := service.ListPorts(seed.ProjectID, app.PortListFilter{
		Tags: app.TagFilter{All: app.NewTagSet("red", "blue")},
	})
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	assert.Equal(t, []string{"blue", "red"}, listed[0].Tags)
	listed[0].Tags[0] = "changed list"
	stored, err := service.ResourceTags(seed.ProjectID, app.TagPort, created.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"blue", "red"}, stored)
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{
		Tags: app.TagFilter{All: app.NewTagSet("changed input")},
	}))
}

func TestCreatePortTagsAllowEmptyAndMoreThanTagUpdateLimit(t *testing.T) {
	seed, service := newPortFixture()
	for _, tags := range [][]string{nil, {}} {
		created, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{Tags: tags})

		require.NoError(t, err)
		assert.Nil(t, created.Tags)
	}
	large := make([]string, app.MaxResourceTags+1)
	for i := range large {
		large[i] = fmt.Sprintf("tag-%02d", i)
	}

	created, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{Tags: large})

	require.NoError(t, err)
	assert.Equal(t, large, created.Tags)
	read, err := service.GetPort(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, large, read.Tags)
}

func TestFailedTaggedPortCreationLeavesAddressAvailable(t *testing.T) {
	seed, service := newPortFixture()
	_, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/30"),
	})
	require.NoError(t, err)
	pairs := []domain.AddressPair{{IPAddress: "10.0.0.3"}, {IPAddress: "10.0.0.3"}}

	_, createErr := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{
		Tags:     []string{"must not be stored"},
		Security: app.PortSecurity{AllowedAddressPairs: &pairs},
	})

	assert.ErrorIs(t, createErr, app.ErrDuplicateAddressPair)
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{}))
	created, err := service.CreatePortWithRequest(seed.ProjectID, seed.ID, app.PortCreate{
		Tags: []string{"replacement"},
	})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.0.0.2"), created.FixedIP)
	assert.Equal(t, []string{"replacement"}, created.Tags)
}
