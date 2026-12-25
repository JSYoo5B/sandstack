package compute_test

import (
	"net/netip"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	otherProject = "other-project"
	otherUser    = "other-user"
)

func (s *ServersSuite) otherRequest(id string) app.ActionRequest {
	return app.ActionRequest{ProjectID: otherProject, UserID: otherUser, RequestID: id}
}

func (s *ServersSuite) prepareOtherProject() (imageID, networkID string) {
	image, err := s.images.Create(otherProject, appimage.CreateOptions{
		Name: "other-image", ContainerFormat: "bare", DiskFormat: "qcow2",
	})
	s.Require().NoError(err)
	s.Require().NoError(s.images.Upload(otherProject, image.ID, qcow2Data("other bytes")))
	network, err := s.network.Create(otherProject, "other-network", false)
	s.Require().NoError(err)
	_, err = s.network.CreateSubnet(otherProject, network.ID, appnetwork.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.30.0.0/24"),
	})
	s.Require().NoError(err)
	return image.ID, network.ID
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/objects/flavor.py#L277-L289
func (s *ServersSuite) TestPublicFlavorsServeEveryProject() {
	flavor, err := s.compute.FindFlavor(app.FlavorAccess{ProjectID: otherProject}, app.FixtureSmallFlavorID)

	s.Require().NoError(err)
	s.Equal("m1.small", flavor.Name)
	s.Len(s.compute.ListFlavors(app.FlavorAccess{ProjectID: otherProject}, app.FlavorFilter{}), 10)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/network/neutron.py#L424-L461
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1435-L1442
func (s *ServersSuite) TestAnotherProjectBootsAndOperatesItsServer() {
	imageID, networkID := s.prepareOtherProject()
	_, err := s.keys.Import(otherUser, "deploy", importedKey, defaultKeyPairQuota)
	s.Require().NoError(err)
	_, primaryKeyErr := s.servers.Create(s.request("req-primary-key"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID, KeyName: "deploy",
	})

	created, err := s.servers.Create(s.otherRequest("req-create"), app.ServerCreate{
		Name: "other-web", ImageID: imageID, FlavorID: app.FixtureFlavorID, KeyName: "deploy",
	})

	s.Require().NoError(err)
	s.ErrorIs(primaryKeyErr, app.ErrKeyPairNotFound)
	serverID := created.Server.ID
	detail, err := s.servers.Get(otherProject, serverID)
	s.Require().NoError(err)
	s.Equal(otherProject, detail.ProjectID)
	s.Equal(otherUser, detail.UserID)
	s.Equal(domain.StatusActive, detail.Status())
	s.Require().Len(detail.Ports, 1)
	port, err := s.network.GetPort(otherProject, detail.Ports[0].ID)
	s.Require().NoError(err)
	s.Equal(otherProject, port.ProjectID)
	s.Equal(networkID, port.NetworkID)
	_, err = s.network.GetPort(serverProject, port.ID)
	s.Error(err)
	_, err = s.servers.Get(serverProject, serverID)
	s.ErrorIs(err, app.ErrServerNotFound)
	s.NotContains(serverIDs(s.servers.List(serverProject, app.ListFilter{})), serverID)
	s.Equal([]string{serverID}, serverIDs(s.servers.List(otherProject, app.ListFilter{})))

	s.Require().NoError(s.servers.Resize(s.otherRequest("req-resize"), serverID, app.FixtureSmallFlavorID, nil))
	s.Require().NoError(s.compute.ConfirmResize(s.otherRequest("req-confirm"), serverID))
	_, err = s.servers.Rebuild(s.otherRequest("req-rebuild"), serverID, app.ServerRebuild{ImageID: imageID})
	s.Require().NoError(err)
	_, err = s.compute.MergeMetadata(
		app.ActionRequest{ProjectID: otherProject}, serverID, map[string]string{"role": "web"},
	)
	s.Require().NoError(err)
	_, err = s.compute.ConsoleOutput(otherProject, serverID, nil)
	s.Require().NoError(err)
	snapshotID, err := s.servers.CreateImage(s.otherRequest("req-snapshot"), serverID, "other-snap", nil)
	s.Require().NoError(err)

	resized, err := s.servers.Get(otherProject, serverID)
	s.Require().NoError(err)
	s.Equal(app.FixtureSmallFlavorID, resized.FlavorID)
	s.Equal(map[string]string{"role": "web"}, resized.Metadata)
	snapshot, err := s.images.Get(otherProject, snapshotID)
	s.Require().NoError(err)
	s.Equal(otherProject, snapshot.ProjectID)
	_, err = s.images.Get(serverProject, snapshotID)
	s.Error(err)
	actions, err := s.compute.ListActions(otherProject, serverID)
	s.Require().NoError(err)
	s.Len(actions, 5)
	for _, action := range actions {
		s.Equal(otherProject, action.ProjectID)
		s.Equal(otherUser, action.UserID)
	}
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1405-L1413
func (s *ServersSuite) TestAnotherProjectCannotOperateServer() {
	request := s.otherRequest("req-other")

	resizeErr := s.servers.Resize(request, "fixture", app.FixtureSmallFlavorID, nil)
	_, rebuildErr := s.servers.Rebuild(request, "fixture", app.ServerRebuild{ImageID: serverImage})
	_, metadataErr := s.compute.MergeMetadata(
		app.ActionRequest{ProjectID: otherProject}, "fixture", map[string]string{"role": "web"},
	)
	_, consoleErr := s.compute.ConsoleOutput(otherProject, "fixture", nil)
	_, snapshotErr := s.servers.CreateImage(request, "fixture", "snap", nil)
	_, interfacesErr := s.servers.ListInterfaces(otherProject, "fixture")
	deleteErr := s.servers.Delete(request, "fixture")

	s.ErrorIs(resizeErr, app.ErrServerNotFound)
	s.ErrorIs(rebuildErr, app.ErrServerNotFound)
	s.ErrorIs(metadataErr, app.ErrServerNotFound)
	s.ErrorIs(consoleErr, app.ErrServerNotFound)
	s.ErrorIs(snapshotErr, app.ErrServerNotFound)
	s.ErrorIs(interfacesErr, app.ErrServerNotFound)
	s.ErrorIs(deleteErr, app.ErrServerNotFound)
	_, err := s.servers.Get(serverProject, "fixture")
	s.NoError(err)
}

func serverIDs(servers []app.ServerDetail) []string {
	ids := make([]string, len(servers))
	for i, server := range servers {
		ids[i] = server.ID
	}
	return ids
}
