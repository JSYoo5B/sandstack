package compute_test

import (
	"net/netip"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type interferingNetworks struct {
	*appnetwork.Service
	beforeCreate func()
	bindError    error
}

func (n interferingNetworks) CreateDevicePort(
	caller appnetwork.Caller, networkID string, address *netip.Addr, securityGroups *[]string,
	deviceID, deviceOwner string,
) (networkdomain.Port, error) {
	if n.beforeCreate != nil {
		n.beforeCreate()
	}
	return n.Service.CreateDevicePort(caller, networkID, address, securityGroups, deviceID, deviceOwner)
}

func (n interferingNetworks) BindPort(
	projectID, portID, deviceID, deviceOwner string,
) (networkdomain.Port, error) {
	if n.bindError != nil {
		return networkdomain.Port{}, n.bindError
	}
	return n.Service.BindPort(projectID, portID, deviceID, deviceOwner)
}

type deviceRecordingVolumes struct {
	*appvolume.Service
	held *[]string
}

func (v deviceRecordingVolumes) HoldDevices(serverID string, devices appvolume.GuestDevices) {
	*v.held = append(*v.held, serverID)
	v.Service.HoldDevices(serverID, devices)
}

func (v deviceRecordingVolumes) ForgetServer(serverID string) {
	*v.held = slices.DeleteFunc(*v.held, func(id string) bool { return id == serverID })
	v.Service.ForgetServer(serverID)
}

func (s *ServersSuite) serversWith(networks interferingNetworks, held *[]string) *app.Servers {
	networks.Service = s.network
	return app.NewServers(s.compute, s.images, networks, deviceRecordingVolumes{s.volumes, held}, s.keys,
		sequence("40000000-0000-4000-8000-"), func() string { return "password" })
}

func (s *ServersSuite) TestCreateFailingWithPortInUseForgetsItsDevices() {
	s.addSubnet(serverNetwork, "10.0.0.0/24")
	port, err := s.network.CreatePort(serverProject, serverNetwork, "web", false, nil)
	s.Require().NoError(err)
	var held []string
	servers := s.serversWith(interferingNetworks{bindError: appnetwork.ErrPortInUse}, &held)

	_, err = servers.Create(s.request("req-1"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: "1",
		Networks: []app.NetworkRequest{{PortID: port.ID}},
	})

	s.ErrorIs(err, app.ErrPortInUse)
	s.Empty(held)
}

func (s *ServersSuite) TestCreateFailsWhenItsServerGroupIsDeletedMeanwhile() {
	s.addSubnet(serverNetwork, "10.0.0.0/24")
	groups := app.NewServerGroups(s.compute, sequence("50000000-0000-4000-8000-"))
	group, err := groups.Create(s.request("req-0"), "spread", "anti-affinity", nil)
	s.Require().NoError(err)
	var held []string
	servers := s.serversWith(interferingNetworks{beforeCreate: func() {
		s.Require().NoError(groups.Delete(serverProject, group.ID))
	}}, &held)

	_, err = servers.Create(s.request("req-1"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: "1", GroupID: group.ID,
		Networks: []app.NetworkRequest{{NetworkID: serverNetwork}},
	})

	s.ErrorIs(err, app.ErrServerGroupNotFound)
	s.Empty(held)
	s.Empty(s.network.ListPorts(serverProject, appnetwork.PortListFilter{}))
}

func (s *ServersSuite) TestDeletedServerForgetsItsDevices() {
	s.addSubnet(serverNetwork, "10.0.0.0/24")
	var held []string
	servers := s.serversWith(interferingNetworks{}, &held)
	created, err := servers.Create(s.request("req-1"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: "1",
		Networks: []app.NetworkRequest{{NetworkID: serverNetwork}},
	})
	s.Require().NoError(err)
	s.Require().Len(held, 1)

	s.Require().NoError(servers.Delete(s.request("req-2"), created.Server.ID))

	s.Empty(held)
}
