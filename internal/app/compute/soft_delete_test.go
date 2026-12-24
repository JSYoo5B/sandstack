package compute_test

import (
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const reclaimInterval = 10 * time.Minute

func (s *ServersSuite) latestAction(serverID string) domain.Action {
	actions, err := s.compute.ListActionsWithDeleted(serverProject, serverID)
	s.Require().NoError(err)
	s.Require().NotEmpty(actions)
	return actions[0]
}

func (s *ServersSuite) softDeletedServer(name string) string {
	s.servers.WithReclaimInterval(reclaimInterval)
	serverID := s.bootFromImage(name, serverImage)
	s.Require().NoError(s.servers.QueueDelete(s.request("req-delete-"+name), serverID))
	return serverID
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3636-L3656
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3658-L3684
func (s *ServersSuite) TestQueueDeleteAndRestoreRecordNovaActions() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.softDeletedServer("web")

	deleted, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	deletion := s.latestAction(serverID)
	restoreErr := s.servers.Restore(s.request("req-restore"), serverID)

	s.Equal(domain.StatusSoftDeleted, deleted.Status())
	vmState, powerState, taskState := app.ServerStates(deleted.Server)
	s.Equal("soft-delete", vmState)
	s.Equal(domain.PowerShutdown, powerState)
	s.Nil(taskState)
	s.True(deleted.TerminatedAt.IsZero())
	s.Equal(domain.ActionDelete, deletion.Name)
	s.Equal([]domain.ActionEvent{{Name: "compute_soft_delete_instance"}}, deletion.Events)
	s.Require().NoError(restoreErr)
	restored, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, restored.Status())
	s.Equal(domain.PowerRunning, restored.PowerState)
	restoration := s.latestAction(serverID)
	s.Equal(domain.ActionRestore, restoration.Name)
	s.Equal([]domain.ActionEvent{{Name: "compute_restore_instance"}}, restoration.Events)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L944-L957
func (s *ServersSuite) TestQueueDeleteRemovesServersNovaCannotSoftDelete() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	immediate := s.bootFromImage("immediate", serverImage)
	s.Require().NoError(s.servers.QueueDelete(s.request("req-immediate"), immediate))

	s.servers.WithReclaimInterval(reclaimInterval)
	s.compute.SetHoldBuilds(true)
	building := s.bootFromImage("building", serverImage)
	s.compute.SetHoldBuilds(false)
	s.Require().NoError(s.servers.QueueDelete(s.request("req-building"), building))

	for _, serverID := range []string{immediate, building} {
		_, err := s.servers.Get(serverProject, serverID)
		s.ErrorIs(err, app.ErrServerNotFound)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11132-L11158
func (s *ServersSuite) TestReclaimDeletesServersOlderThanTheInterval() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	first := s.softDeletedServer("first")
	s.start = s.start.Add(time.Minute)
	repeated := s.bootFromImage("repeated", serverImage)
	s.Require().NoError(s.servers.QueueDelete(s.request("req-delete"), repeated))
	actions := s.actionNames(first)

	s.start = s.start.Add(reclaimInterval - time.Minute)
	s.servers.ReclaimDeleted()
	_, atInterval := s.servers.Get(serverProject, first)
	s.Require().NoError(s.servers.QueueDelete(s.request("req-delete-again"), repeated))
	s.start = s.start.Add(time.Minute + time.Second)
	s.servers.ReclaimDeleted()

	s.NoError(atInterval)
	_, err := s.servers.Get(serverProject, first)
	s.ErrorIs(err, app.ErrServerNotFound)
	reclaimed, err := s.compute.ListActionsWithDeleted(serverProject, first)
	s.Require().NoError(err)
	s.Len(reclaimed, len(actions))
	_, err = s.servers.Get(serverProject, repeated)
	s.NoError(err)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2822-L2836
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/instance.py#L1645-L1665
func (s *ServersSuite) TestSoftDeletedServersLeaveTheQuotaUntilRestored() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.softDeletedServer("web")
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaInstances, Limit: 1})

	usage := s.compute.QuotaDetail(serverProject, "")[app.QuotaInstances].InUse
	refused := s.servers.Restore(s.request("req-refused"), serverID)

	s.Equal(1, usage)
	s.ErrorIs(refused, app.ErrQuotaExceeded)
	s.EqualError(refused, "Quota exceeded for instances: Requested 1, but already used 1 of 1 instances")
	detail, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusSoftDeleted, detail.Status())
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaInstances, Limit: 2})
	s.NoError(s.servers.Restore(s.request("req-restore"), serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/instance_group.py#L503-L525
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_groups.py#L44-L75
func (s *ServersSuite) TestSoftDeletedMemberFreesTheAntiAffinityHost() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	s.servers.WithReclaimInterval(reclaimInterval)
	groups := s.serverGroups()
	group, err := groups.Create(s.request("req-group"), "web", domain.PolicyAntiAffinity, nil)
	s.Require().NoError(err)
	first := s.groupMember(group.ID, "first").Server.ID

	s.Require().NoError(s.servers.QueueDelete(s.request("req-delete"), first))
	emptied, err := groups.Get(serverProject, group.ID)
	s.Require().NoError(err)
	second := s.groupMember(group.ID, "second").Server.ID
	s.Require().NoError(s.servers.Restore(s.request("req-restore"), first))
	restored, err := groups.Get(serverProject, group.ID)

	s.Require().NoError(err)
	s.Empty(emptied.Members)
	detail, err := s.servers.Get(serverProject, second)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, detail.Status())
	s.ElementsMatch([]string{first, second}, restored.Members)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2592-L2606
func (s *ServersSuite) TestQueueDeleteConfirmsTheResize() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	s.servers.WithReclaimInterval(reclaimInterval)
	serverID := s.resizedServer("resized")

	s.Require().NoError(s.servers.QueueDelete(s.request("req-delete"), serverID))

	detail, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusSoftDeleted, detail.Status())
	s.Equal([]string{domain.ActionDelete, domain.ActionConfirmResize}, s.actionNames(serverID)[:2])
	s.Equal([]string{domain.MigrationStatusConfirmed}, s.migrationStatuses())
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3632-L3656
func (s *ServersSuite) TestHeldSoftDeleteFinishesOrKeepsTheServer() {
	for _, failed := range []bool{false, true} {
		s.Run(map[bool]string{false: "finished", true: "failed"}[failed], func() {
			s.SetupTest()
			s.addSubnet(serverNetwork, "10.20.0.0/24")
			s.servers.WithReclaimInterval(reclaimInterval)
			serverID := s.bootFromImage("web", serverImage)
			s.compute.SetHoldActions(true)

			s.Require().NoError(s.servers.QueueDelete(s.request("req-delete"), serverID))
			held, err := s.servers.Get(serverProject, serverID)
			s.Require().NoError(err)
			s.Require().NoError(s.servers.FinishAction(serverID, failed))

			s.Equal(domain.StatusActive, held.Status())
			s.Equal("soft-deleting", held.TaskState)
			settled, err := s.servers.Get(serverProject, serverID)
			s.Require().NoError(err)
			s.Empty(settled.TaskState)
			event := domain.ActionEvent{Name: "compute_soft_delete_instance"}
			want := domain.StatusSoftDeleted
			if failed {
				event.Failure, want = "Injected action failure", domain.StatusActive
			}
			s.Equal(want, settled.Status())
			s.Equal([]domain.ActionEvent{event}, s.latestAction(serverID).Events)
		})
	}
}
