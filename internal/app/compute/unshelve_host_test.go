package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4697-L4776
func (s *ServersSuite) TestUnshelveToHost() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.Require().NoError(s.servers.Shelve(s.request("req-shelve"), serverID))
	allowed := func() bool { return true }
	unshelve := func(destination app.ServerUnshelve) error {
		return s.servers.UnshelveTo(s.request("req-unshelve"), serverID, destination)
	}

	forbidden := unshelve(app.ServerUnshelve{Host: app.ComputeHost, AuthorizeHost: func() bool { return false }})
	unknown := unshelve(app.ServerUnshelve{Host: "elsewhere", AuthorizeHost: allowed})
	err := unshelve(app.ServerUnshelve{SetZone: true, Host: app.ComputeHost, AuthorizeHost: allowed})

	s.ErrorIs(forbidden, app.ErrUnshelveHostForbidden)
	s.ErrorIs(unknown, app.ErrComputeHostNotFound)
	s.Require().NoError(err)
	server, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, server.Status())
}
