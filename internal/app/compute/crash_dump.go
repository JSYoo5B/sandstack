package compute

import domain "github.com/JSYoo5B/sandstack/internal/domain/compute"

var crashDumpStates = []domain.Status{
	domain.StatusActive, domain.StatusPaused, domain.StatusRescued, domain.StatusResized, domain.StatusError,
}

// TriggerCrashDump records Nova's trigger_crash_dump action without changing
// the server state.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2901-L2911
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4486-L4503
func (s *Service) TriggerCrashDump(request ActionRequest, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if !record.server.Placed {
		return &NotReadyError{ServerID: serverID}
	}
	if err := checkLaunchedState(domain.ActionTriggerCrashDump, record.server, crashDumpStates...); err != nil {
		return err
	}
	s.recordAction(record, request, domain.ActionTriggerCrashDump)
	event := actionEventNames[domain.ActionTriggerCrashDump]
	if record.guestGone {
		setEvents(record, guestNotFound(record.server), event...)
		return nil
	}
	if _, power, _ := ServerStates(record.server); power == domain.PowerShutdown {
		fault := guestNotRunning(record.server)
		setEvents(record, fault.Message, event...)
		s.recordFault(record, fault)
	}
	return nil
}
