package compute_test

import (
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func (s *ServersSuite) resizedServer(name string) string {
	serverID := s.bootFromImage(name, serverImage)
	s.Require().NoError(s.servers.Resize(s.request("req-resize-"+name), serverID, app.FixtureSmallFlavorID, nil))
	return serverID
}

func (s *ServersSuite) migrationStatuses() []string {
	migrations, err := s.compute.ListMigrations(app.MigrationFilter{})
	s.Require().NoError(err)
	statuses := make([]string, len(migrations))
	for i, migration := range migrations {
		statuses[i] = migration.Status
	}
	return statuses
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/migrate.py#L158-L166
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L443-L446
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6650
func (s *ServersSuite) TestResizeRecordsAFinishedMigration() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")

	serverID := s.resizedServer("web")

	migrations, err := s.compute.ListMigrations(app.MigrationFilter{})
	s.Require().NoError(err)
	updated := s.start
	s.Equal([]domain.Migration{{
		ID: 1, UUID: "30000000-0000-4000-8000-000000000002", ServerID: serverID,
		Type: "resize", Status: "finished",
		SourceCompute: "sandstack", SourceNode: "sandstack", DestCompute: "sandstack", DestNode: "sandstack",
		DestHost: "127.0.0.1", OldFlavorInternalID: 1, NewFlavorInternalID: 2,
		UserID: serverUser, ProjectID: serverProject, CreatedAt: s.start, UpdatedAt: &updated,
	}}, migrations)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L656
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L5628
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2658-L2700
func (s *ServersSuite) TestConfirmRevertAndDeleteCloseTheResizeMigration() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	confirmed := s.resizedServer("confirmed")
	reverted := s.resizedServer("reverted")
	deleted := s.resizedServer("deleted")
	s.start = s.start.Add(time.Minute)

	s.Require().NoError(s.compute.ConfirmResize(s.request("req-confirm"), confirmed))
	s.Require().NoError(s.compute.RevertResize(s.request("req-revert"), reverted))
	s.Require().NoError(s.servers.Delete(s.request("req-delete"), deleted))

	s.Equal([]string{"confirmed", "reverted", "confirmed"}, s.migrationStatuses())
	migrations, err := s.compute.ListMigrations(app.MigrationFilter{ServerID: &reverted})
	s.Require().NoError(err)
	s.Require().Len(migrations, 1)
	s.Equal(s.start, *migrations[0].UpdatedAt)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3363-L3434
func (s *ServersSuite) TestListMigrationsFiltersAndPagesNewestFirst() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	first := s.resizedServer("first")
	second := s.resizedServer("second")
	s.Require().NoError(s.compute.ConfirmResize(s.request("req-confirm"), first))
	finished := "finished"
	other := "other"
	host := "sandstack"
	one := 1
	zero := 0

	byStatus, statusErr := s.compute.ListMigrations(app.MigrationFilter{Status: &finished})
	byHost, hostErr := s.compute.ListMigrations(app.MigrationFilter{Host: &host, SourceCompute: &other})
	bySource, sourceErr := s.compute.ListMigrations(app.MigrationFilter{SourceCompute: &other})
	page, pageErr := s.compute.ListMigrations(app.MigrationFilter{Sorted: true, Limit: &one})
	next, nextErr := s.compute.ListMigrations(app.MigrationFilter{Sorted: true, Marker: &page[0].UUID})
	empty, emptyErr := s.compute.ListMigrations(app.MigrationFilter{Sorted: true, Limit: &zero, Marker: &other})
	_, markerErr := s.compute.ListMigrations(app.MigrationFilter{Sorted: true, Marker: &other})

	s.Require().NoError(statusErr)
	s.Require().NoError(hostErr)
	s.Require().NoError(sourceErr)
	s.Require().NoError(pageErr)
	s.Require().NoError(nextErr)
	s.Require().NoError(emptyErr)
	s.Require().Len(byStatus, 1)
	s.Equal(second, byStatus[0].ServerID)
	s.Len(byHost, 2)
	s.Empty(bySource)
	s.Require().Len(page, 1)
	s.Equal(second, page[0].ServerID)
	s.Require().Len(next, 1)
	s.Equal(first, next[0].ServerID)
	s.Empty(empty)
	s.ErrorIs(markerErr, app.ErrMigrationMarkerNotFound)
}

func (s *ServersSuite) TestFindServerMigrationMatchesTheServerAndIntegerID() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.resizedServer("web")

	found, foundErr := s.compute.FindServerMigration(serverID, " 1 ")
	_, otherServer := s.compute.FindServerMigration("fixture", "1")
	_, invalid := s.compute.FindServerMigration(serverID, "one")

	s.Require().NoError(foundErr)
	s.Equal(1, found.ID)
	s.ErrorIs(otherServer, app.ErrMigrationNotFound)
	s.ErrorIs(invalid, app.ErrMigrationNotFound)
}
