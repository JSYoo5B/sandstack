package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type portFixedIPsSuite struct {
	suite.Suite
	service *app.Service
	network domain.Network
	first   domain.Subnet
	second  domain.Subnet
	foreign domain.Subnet
}

func TestPortFixedIPs(t *testing.T) {
	suite.Run(t, new(portFixedIPsSuite))
}

func (s *portFixedIPsSuite) SetupTest() {
	seed, service := newPortFixture()
	s.service, s.network = service, seed
	s.first = s.createSubnet(seed, "10.0.2.0/29")
	s.second = s.createSubnet(seed, "10.0.3.0/29")
	other, err := service.Create(seed.ProjectID, "other", false)
	s.Require().NoError(err)
	s.foreign = s.createSubnet(other, "10.0.4.0/29")
}

func (s *portFixedIPsSuite) createSubnet(network domain.Network, cidr string) domain.Subnet {
	subnet, err := s.service.CreateSubnet(network.ProjectID, network.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix(cidr), EnableDHCP: true,
	})
	s.Require().NoError(err)
	return subnet
}

func (s *portFixedIPsSuite) createPort(fixedIPs ...app.FixedIPRequest) (domain.Port, error) {
	return s.service.CreatePortWithRequest(s.network.ProjectID, s.network.ID, app.PortCreate{FixedIPs: &fixedIPs})
}

func (s *portFixedIPsSuite) TestCreateAllocatesRequestedAddressesBeforeSubnetOnlyEntries() {
	t := s.T()

	port, err := s.createPort(
		app.FixedIPRequest{SubnetID: s.second.ID},
		app.FixedIPRequest{SubnetID: s.first.ID},
		app.FixedIPRequest{Address: netip.MustParseAddr("10.0.2.2")},
		app.FixedIPRequest{SubnetID: s.first.ID},
	)

	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{
		{SubnetID: s.first.ID, Address: netip.MustParseAddr("10.0.2.2")},
		{SubnetID: s.first.ID, Address: netip.MustParseAddr("10.0.2.3")},
		{SubnetID: s.first.ID, Address: netip.MustParseAddr("10.0.2.4")},
		{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.2")},
	}, port.FixedIPs())
	assert.Equal(t, s.first.ID, port.SubnetID)
	assert.Equal(t, netip.MustParseAddr("10.0.2.2"), port.FixedIP)
	stored, err := s.service.GetPort(s.network.ProjectID, port.ID)
	require.NoError(t, err)
	assert.Equal(t, port, stored)
}

func (s *portFixedIPsSuite) TestCreateRejectsInvalidEntriesWithoutStoringAPort() {
	t := s.T()
	occupied, err := s.createPort(app.FixedIPRequest{SubnetID: s.first.ID})
	require.NoError(t, err)
	missing := fixtureID(99)
	exhausting := make([]app.FixedIPRequest, 5)
	for i := range exhausting {
		exhausting[i] = app.FixedIPRequest{SubnetID: s.first.ID}
	}

	for name, test := range map[string]struct {
		fixedIPs []app.FixedIPRequest
		check    func(error)
	}{
		"subnet on another network": {
			fixedIPs: []app.FixedIPRequest{{Address: occupied.FixedIP}, {SubnetID: s.foreign.ID}},
			check: func(err error) {
				var target *app.FixedIPSubnetError
				require.ErrorAs(t, err, &target)
				assert.Equal(t, app.FixedIPSubnetError{NetworkID: s.network.ID, SubnetID: s.foreign.ID}, *target)
			},
		},
		"missing subnet": {
			fixedIPs: []app.FixedIPRequest{{SubnetID: missing}},
			check: func(err error) {
				var target *app.FixedIPSubnetNotFoundError
				require.ErrorAs(t, err, &target)
				assert.Equal(t, missing, target.SubnetID)
			},
		},
		"no selector": {
			fixedIPs: []app.FixedIPRequest{{SubnetID: s.first.ID}, {}},
			check:    func(err error) { assert.ErrorIs(t, err, app.ErrFixedIPSelector) },
		},
		"address outside the network": {
			fixedIPs: []app.FixedIPRequest{{Address: netip.MustParseAddr("10.0.4.2")}},
			check:    func(err error) { assert.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork) },
		},
		"address outside the subnet": {
			fixedIPs: []app.FixedIPRequest{{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.2.5")}},
			check:    func(err error) { assert.ErrorIs(t, err, app.ErrPortInvalidIPForSubnet) },
		},
		"allocated address": {
			fixedIPs: []app.FixedIPRequest{{SubnetID: s.second.ID}, {Address: occupied.FixedIP}},
			check:    func(err error) { assert.ErrorIs(t, err, app.ErrPortIPAlreadyAllocated) },
		},
		"exhausted subnet": {
			fixedIPs: exhausting,
			check: func(err error) {
				var target *app.PortIPExhaustedError
				require.ErrorAs(t, err, &target)
				assert.Equal(t, s.network.ID, target.NetworkID)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.createPort(test.fixedIPs...)

			test.check(err)
			assert.Equal(t, []domain.Port{occupied}, s.service.ListPorts(s.network.ProjectID, app.PortListFilter{}))
		})
	}
}

func (s *portFixedIPsSuite) TestCreateOnNetworkWithoutSubnetsRequiresSubnets() {
	t := s.T()
	empty, err := s.service.Create(s.network.ProjectID, "empty", false)
	require.NoError(t, err)

	_, err = s.service.CreatePortWithRequest(empty.ProjectID, empty.ID, app.PortCreate{
		FixedIPs: &[]app.FixedIPRequest{{Address: netip.MustParseAddr("10.0.2.2")}},
	})
	assert.ErrorIs(t, err, app.ErrFixedIPRequiresSubnets)
	port, err := s.service.CreatePortWithRequest(empty.ProjectID, empty.ID, app.PortCreate{
		FixedIPs: &[]app.FixedIPRequest{},
	})

	require.NoError(t, err)
	assert.Empty(t, port.FixedIPs())
}

func (s *portFixedIPsSuite) TestUpdateKeepsMatchingAddressesAndReleasesRemovedOnes() {
	t := s.T()
	port, err := s.createPort(
		app.FixedIPRequest{SubnetID: s.first.ID},
		app.FixedIPRequest{SubnetID: s.first.ID},
		app.FixedIPRequest{SubnetID: s.second.ID},
	)
	require.NoError(t, err)

	updated, err := s.service.UpdatePort(s.network.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{
			{SubnetID: s.first.ID},
			{Address: netip.MustParseAddr("10.0.3.6")},
			{SubnetID: s.second.ID},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{
		{SubnetID: s.first.ID, Address: netip.MustParseAddr("10.0.2.3")},
		{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.2")},
		{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.6")},
	}, updated.FixedIPs())
	assert.Equal(t, port.RevisionNumber+1, updated.RevisionNumber)
	reused, err := s.createPort(app.FixedIPRequest{Address: netip.MustParseAddr("10.0.2.2")})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.0.2.2"), reused.FixedIP)
}

func (s *portFixedIPsSuite) TestUpdateAddsAnotherAddressOnASubnetItAlreadyUses() {
	t := s.T()
	port, err := s.createPort(
		app.FixedIPRequest{SubnetID: s.first.ID},
		app.FixedIPRequest{SubnetID: s.second.ID},
	)
	require.NoError(t, err)

	updated, err := s.service.UpdatePort(s.network.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{SubnetID: s.second.ID}, {SubnetID: s.second.ID}},
	})

	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{
		{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.2")},
		{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.3")},
	}, updated.FixedIPs())
}

func (s *portFixedIPsSuite) TestRejectedUpdateLeavesAddressesUnchanged() {
	t := s.T()
	port, err := s.createPort(app.FixedIPRequest{SubnetID: s.first.ID}, app.FixedIPRequest{SubnetID: s.second.ID})
	require.NoError(t, err)
	occupied, err := s.createPort(app.FixedIPRequest{SubnetID: s.second.ID})
	require.NoError(t, err)

	_, err = s.service.UpdatePort(s.network.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{SubnetID: s.first.ID}, {Address: occupied.FixedIP}},
	})

	assert.ErrorIs(t, err, app.ErrPortIPAlreadyAllocated)
	stored, err := s.service.GetPort(s.network.ProjectID, port.ID)
	require.NoError(t, err)
	assert.Equal(t, port, stored)
}

func (s *portFixedIPsSuite) TestSecondaryAddressesTakePartInFiltersAndSubnetUse() {
	t := s.T()
	port, err := s.createPort(app.FixedIPRequest{SubnetID: s.first.ID}, app.FixedIPRequest{SubnetID: s.second.ID})
	require.NoError(t, err)
	listed := func(filter app.PortListFilter) []domain.Port {
		return s.service.ListPorts(s.network.ProjectID, filter)
	}

	assert.Equal(t, []domain.Port{port}, listed(app.PortListFilter{FixedAddresses: []string{"10.0.3.2"}}))
	assert.Equal(t, []domain.Port{port}, listed(app.PortListFilter{FixedSubnetIDs: []string{s.second.ID}}))
	assert.Equal(t, []domain.Port{port}, listed(app.PortListFilter{
		FixedAddresses: []string{"10.0.2.2"}, FixedSubnetIDs: []string{s.second.ID},
	}))
	assert.Equal(t, []domain.Port{port}, listed(app.PortListFilter{FixedAddressSubstrings: []string{"0.3."}}))
	assert.ErrorIs(t, s.service.DeleteSubnet(s.network.ProjectID, s.second.ID), app.ErrSubnetInUse)
}

func (s *portFixedIPsSuite) TestOmittedFixedIPsTakeOneAddressFromTheFirstSubnetWithRoom() {
	t := s.T()
	fill := func(subnetID string, count int) {
		requests := make([]app.FixedIPRequest, count)
		for i := range requests {
			requests[i] = app.FixedIPRequest{SubnetID: subnetID}
		}
		_, err := s.createPort(requests...)
		require.NoError(t, err)
	}
	automatic := func() (domain.Port, error) {
		return s.service.CreatePortWithRequest(s.network.ProjectID, s.network.ID, app.PortCreate{})
	}

	first, err := automatic()
	require.NoError(t, err)
	fill(s.first.ID, 4)
	second, err := automatic()
	require.NoError(t, err)
	fill(s.second.ID, 4)
	_, err = automatic()

	assert.Equal(t, []domain.FixedIP{{SubnetID: s.first.ID, Address: netip.MustParseAddr("10.0.2.2")}}, first.FixedIPs())
	assert.Equal(t, []domain.FixedIP{{SubnetID: s.second.ID, Address: netip.MustParseAddr("10.0.3.2")}}, second.FixedIPs())
	var exhausted *app.PortIPExhaustedError
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, s.network.ID, exhausted.NetworkID)
}
