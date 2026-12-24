package compute

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	eventBuild           = "compute__do_build_and_run_instance"
	eventScheduleBuild   = "conductor_schedule_and_build_instances"
	eventPowerUpdate     = "compute_power_update"
	eventExtendVolume    = "compute_extend_volume"
	eventImageInfo       = "get_image_info"
	eventScheduling      = "schedule_instances"
	eventUnshelve        = "compute_unshelve_instance"
	eventRebuildServer   = "rebuild_server"
	eventRebuild         = "compute_rebuild_instance"
	eventRescue          = "compute_rescue_instance"
	eventMigrateServer   = "conductor_migrate_server"
	eventColdMigrate     = "cold_migrate"
	eventLiveMigrate     = "conductor_live_migrate_instance"
	eventShelveOffload   = "compute_shelve_offload_instance"
	eventShelveInstance  = "compute_shelve_instance"
	eventStart           = "compute_start_instance"
	eventReboot          = "compute_reboot_instance"
	eventAllowShare      = "compute_allow_share"
	eventDenyShare       = "compute_deny_share"
	eventAttachInterface = "compute_attach_interface"
	eventDetachInterface = "compute_detach_interface"
	eventTerminate       = "compute_terminate_instance"
	eventSoftDelete      = "compute_soft_delete_instance"
	eventStop            = "compute_stop_instance"
	eventSnapshot        = "compute_snapshot_instance"
	eventBackup          = "compute_backup_instance"
	eventVolumeSnapshot  = "api_snapshot_instance"
	eventShelvedAttach   = "api_attach_volume"
	eventShelvedDetach   = "api_detach_volume"
)

var actionEventNames = map[string][]string{
	domain.ActionDelete:           {eventTerminate},
	domain.ActionRestore:          {"compute_restore_instance"},
	domain.ActionStop:             {eventStop},
	domain.ActionStart:            {eventStart},
	domain.ActionReboot:           {eventReboot},
	domain.ActionPause:            {"compute_pause_instance"},
	domain.ActionUnpause:          {"compute_unpause_instance"},
	domain.ActionSuspend:          {"compute_suspend_instance"},
	domain.ActionResume:           {"compute_resume_instance"},
	domain.ActionAttachVolume:     {"compute_attach_volume"},
	domain.ActionSwapVolume:       {"compute_swap_volume"},
	domain.ActionDetachVolume:     {"compute_detach_volume"},
	domain.ActionAttachInterface:  {eventAttachInterface},
	domain.ActionDetachInterface:  {eventDetachInterface},
	domain.ActionRescue:           {eventRescue},
	domain.ActionUnrescue:         {"compute_unrescue_instance"},
	domain.ActionTriggerCrashDump: {"compute_trigger_crash_dump"},
	domain.ActionExtendVolume:     {eventExtendVolume},
	domain.ActionChangePassword:   {"compute_set_admin_password"},
	domain.ActionCreateBackup:     {eventBackup},
	domain.ActionResize: {
		eventMigrateServer, eventColdMigrate, "compute_prep_resize", "compute_resize_instance", "compute_finish_resize",
	},
	domain.ActionConfirmResize: {"compute_confirm_resize"},
	domain.ActionRevertResize:  {"compute_revert_resize", "compute_finish_revert_resize"},
	domain.ActionAttachShare:   {eventAllowShare},
	domain.ActionDetachShare:   {eventDenyShare},
	domain.ActionRebuild:       {eventRebuildServer, eventRebuild},
}

// successEvents lists, oldest first, the events Nova's API, conductor and
// compute services record while they perform the action.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5169-L5215
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5297-L5435
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4085-L4095
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5786-L5797
func successEvents(server domain.Server, action string) []domain.ActionEvent {
	var names []string
	switch {
	case action == domain.ActionShelve && server.BootVolume != nil, action == domain.ActionShelveOffload:
		names = []string{eventShelveOffload}
	case action == domain.ActionShelve:
		names = []string{eventShelveInstance}
	case action == domain.ActionUnshelve:
		if server.ShelvedImageID != "" {
			names = []string{eventImageInfo}
		}
		names = append(names, eventScheduling, eventUnshelve)
	case action == domain.ActionLock:
		names = []string{"api_lock"}
	case action == domain.ActionUnlock:
		names = []string{"api_unlock"}
	case action == domain.ActionCreateImage && server.BootVolume != nil:
		names = []string{eventVolumeSnapshot}
	case action == domain.ActionAttachVolume && server.Status() == domain.StatusShelvedOffloaded:
		names = []string{eventShelvedAttach}
	case action == domain.ActionDetachVolume && server.Status() == domain.StatusShelvedOffloaded:
		names = []string{eventShelvedDetach}
	case !server.Placed:
	case action == domain.ActionCreateImage:
		names = []string{eventSnapshot}
	case server.Status() == domain.StatusShutoff &&
		(action == domain.ActionRebuild || action == domain.ActionRevertResize):
		names = append(slices.Clone(actionEventNames[action]), eventStop)
	default:
		names = actionEventNames[action]
	}
	var events []domain.ActionEvent
	for _, name := range names {
		events = append(events, domain.ActionEvent{Name: name})
	}
	return events
}

// setEvents replaces the events of the newest action record. A failure marks
// the last event and the action as failed.
func setEvents(record *serverRecord, failure string, names ...string) {
	action := &record.actions[len(record.actions)-1]
	action.Events = make([]domain.ActionEvent, len(names))
	for i, name := range names {
		action.Events[i] = domain.ActionEvent{Name: name}
	}
	if failure != "" {
		action.Events[len(names)-1].Failure = failure
		action.Message = "Error"
	}
}

// failMigrateEvents fails both conductor events, because the exception leaves
// the cold_migrate step and then the method that runs it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L357-L364
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L418-L435
func failMigrateEvents(record *serverRecord, failure string) {
	setEvents(record, failure, eventMigrateServer, eventColdMigrate)
	record.actions[len(record.actions)-1].Events[0].Failure = failure
}

func noHostFor(operation string) string {
	return ErrNoValidHost.Error() + "No valid host found for " + operation
}

// heldImageAction finds the action that queued the server's pending image.
func heldImageAction(record *serverRecord) *domain.Action {
	for i := range slices.Backward(record.actions) {
		switch record.actions[i].Name {
		case domain.ActionCreateImage, domain.ActionCreateBackup:
			return &record.actions[i]
		}
	}
	return nil
}

func settleHeldImage(action *domain.Action, failure string, finished time.Time) {
	event := eventSnapshot
	if action.Name == domain.ActionCreateBackup {
		event = eventBackup
	}
	action.UpdatedAt = finished
	action.Events = []domain.ActionEvent{{Name: event, Failure: failure}}
	if failure != "" {
		action.Message = "Error"
	}
}

// finishHeldImage records the outcome of the image upload. Only a backup's
// event fails with it, because Nova ends a snapshot's event once the upload
// starts in the background. Both record a fault.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4643
func (s *Service) finishHeldImage(record *serverRecord, failed bool) {
	action := heldImageAction(record)
	if action == nil {
		return
	}
	failure := ""
	if failed {
		s.recordFault(record, domain.Fault{
			Code: http.StatusInternalServerError, Message: heldActionFailure, Exception: "NovaException",
		})
		if action.Name == domain.ActionCreateBackup {
			failure = heldActionFailure
		}
	}
	settleHeldImage(action, failure, s.now().UTC())
}

// abandonHeldImage records what the compute service finds at its next task
// state update. It stops quietly on a server being deleted, and fails when the
// task state was reset. A compute service that is down does neither.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4604-L4693
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L2367-L2402
func (s *Service) abandonHeldImage(record *serverRecord, reset bool) {
	action := heldImageAction(record)
	if action == nil || s.computeHost.down() {
		return
	}
	if !reset {
		settleHeldImage(action, "", s.now().UTC())
		return
	}
	expected := domain.TaskImageSnapshotPending
	if action.Name == domain.ActionCreateBackup {
		expected = domain.TaskImageBackup
	}
	failure := fmt.Sprintf(
		"Conflict updating instance %s. Expected: {'task_state': ['%s']}. Actual: {'task_state': None}",
		record.server.ID, expected)
	settleHeldImage(action, failure, s.now().UTC())
	s.recordFault(record, domain.Fault{
		Code: http.StatusInternalServerError, Message: failure, Exception: "UnexpectedTaskStateError",
	})
}

// finishHeldBuild records the outcome of a build that was held in BUILD.
func finishHeldBuild(record *serverRecord, rejection string, finished time.Time) {
	index := slices.IndexFunc(record.actions, func(action domain.Action) bool {
		return action.Name == domain.ActionCreate
	})
	if index < 0 {
		return
	}
	action := &record.actions[index]
	action.UpdatedAt = finished
	if rejection != "" {
		action.Events = []domain.ActionEvent{{Name: eventScheduleBuild, Failure: rejection}}
		action.Message = "Error"
		return
	}
	action.Events = []domain.ActionEvent{{Name: eventBuild}}
}
