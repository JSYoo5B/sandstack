package compute

import (
	"errors"
	"net/http"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrActionNotPending = errors.New("the server has no pending action")
	ErrNotResized       = errors.New("Instance has not been resized.")
)

const heldActionFailure = "Injected action failure"

const (
	taskRebooting       = "rebooting"
	taskRebootingHard   = "rebooting_hard"
	taskRebuilding      = "rebuilding"
	taskPoweringOn      = "powering-on"
	taskPoweringOff     = "powering-off"
	taskPausing         = "pausing"
	taskUnpausing       = "unpausing"
	taskSuspending      = "suspending"
	taskResuming        = "resuming"
	taskResizePrep      = "resize_prep"
	taskResizeReverting = "resize_reverting"
	taskRescuing        = "rescuing"
	taskUnrescuing      = "unrescuing"
	taskShelving        = "shelving"
	taskOffloading      = "shelving_offloading"
	taskUnshelving      = "unshelving"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/task_states.py#L113-L121
var hardRebootTasks = []string{
	taskRebooting, taskRebootingHard, taskResuming, taskUnpausing, taskPausing, taskSuspending,
}

var actionsFailingToError = []string{
	domain.ActionDelete, domain.ActionReboot, domain.ActionRebuild, domain.ActionSuspend, domain.ActionResume,
	domain.ActionRescue, domain.ActionUnrescue, domain.ActionConfirmResize, domain.ActionRevertResize,
}

type heldAction struct {
	name   string
	index  int
	finish func() error
	fail   func() error
}

type finishedAction struct {
	failed  bool
	actions int
}

func (s *Service) SetHoldActions(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdActions = enabled
}

func (s *Service) perform(
	record *serverRecord, request ActionRequest, action, taskState string, effect, fail func() error,
) error {
	if !s.holdActions {
		record.abandonHeld()
		return effect()
	}
	record.server.TaskState = taskState
	record.server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, action)
	index := len(record.actions) - 1
	record.actions[index].Events = nil
	if fail == nil {
		fail = func() error {
			s.failHeldAction(record, request, action)
			return nil
		}
	}
	record.held = &heldAction{name: action, index: index, finish: effect, fail: fail}
	record.finished = nil
	return nil
}

func (s *Service) failHeldAction(record *serverRecord, request ActionRequest, action string) {
	s.failAction(record, request, action, domain.Fault{
		Code: http.StatusInternalServerError, Message: heldActionFailure, Exception: "NovaException",
	})
}

func (s *Service) failAction(record *serverRecord, request ActionRequest, action string, fault domain.Fault) {
	s.recordAction(record, request, action)
	latest := &record.actions[len(record.actions)-1]
	switch {
	case action == domain.ActionRevertResize && len(latest.Events) > 1:
		latest.Events = latest.Events[:1]
	case action == domain.ActionRebuild && len(latest.Events) > 2:
		latest.Events = latest.Events[:2]
	}
	if last := len(latest.Events) - 1; last >= 0 {
		latest.Events[last].Failure = fault.Message
	}
	latest.Message = "Error"
	record.server.UpdatedAt = s.now().UTC()
	switch action {
	case domain.ActionRebuild:
		record.claim = hostClaim{state: claimDropped}
	case domain.ActionRevertResize:
		s.strandClaim(record)
	}
	if action == domain.ActionConfirmResize || action == domain.ActionRevertResize {
		s.closeResizeMigration(record.server.ID, domain.MigrationStatusError)
		record.server.Resize = nil
	}
	if slices.Contains(actionsFailingToError, action) {
		s.failServer(record, fault)
		return
	}
	s.recordFault(record, fault)
}

func (r *serverRecord) abandonHeld() {
	if r.held != nil {
		r.held, r.server.TaskState = nil, ""
	}
}

func (r *serverRecord) holds(action string) bool {
	return r.held != nil && r.held.name == action
}

func (s *Servers) FinishAction(serverID string, failed bool) error {
	s.allocation.Lock()
	defer s.allocation.Unlock()
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	held := record.held
	if held == nil {
		if record.finished != nil && *record.finished == (finishedAction{failed, len(record.actions)}) {
			return nil
		}
		return ErrActionNotPending
	}
	record.abandonHeld()
	recorded := len(record.actions)
	outcome := held.finish
	if failed {
		outcome = held.fail
	}
	if err := outcome(); err != nil {
		return err
	}
	s.compute.settleHeldRecord(record, held, recorded)
	record.finished = &finishedAction{failed, len(record.actions)}
	return nil
}

func (s *Service) settleHeldRecord(record *serverRecord, held *heldAction, recorded int) {
	for i := len(record.actions) - 1; i >= recorded; i-- {
		if record.actions[i].Name != held.name {
			continue
		}
		action := &record.actions[held.index]
		action.Events, action.Message = record.actions[i].Events, record.actions[i].Message
		action.UpdatedAt = s.now().UTC()
		record.actions = slices.Delete(record.actions, i, i+1)
		break
	}
	if gone, ok := s.deleted[record.server.ID]; ok {
		gone.actions = record.actions
	}
}
