package compute

import (
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	eventBuild           = "compute__do_build_and_run_instance"
	eventScheduleBuild   = "conductor_schedule_and_build_instances"
	eventPowerUpdate     = "compute_power_update"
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
	eventTerminate       = "compute_terminate_instance"
)

var actionEventNames = map[string][]string{
	domain.ActionDelete:           {eventTerminate},
	domain.ActionStop:             {"compute_stop_instance"},
	domain.ActionStart:            {eventStart},
	domain.ActionReboot:           {eventReboot},
	domain.ActionPause:            {"compute_pause_instance"},
	domain.ActionUnpause:          {"compute_unpause_instance"},
	domain.ActionSuspend:          {"compute_suspend_instance"},
	domain.ActionResume:           {"compute_resume_instance"},
	domain.ActionAttachVolume:     {"compute_attach_volume"},
	domain.ActionDetachVolume:     {"compute_detach_volume"},
	domain.ActionAttachInterface:  {eventAttachInterface},
	domain.ActionDetachInterface:  {"compute_detach_interface"},
	domain.ActionRescue:           {eventRescue},
	domain.ActionUnrescue:         {"compute_unrescue_instance"},
	domain.ActionTriggerCrashDump: {"compute_trigger_crash_dump"},
	domain.ActionExtendVolume:     {"compute_extend_volume"},
	domain.ActionChangePassword:   {"compute_set_admin_password"},
	domain.ActionCreateBackup:     {"compute_backup_instance"},
	domain.ActionResize: {
		eventMigrateServer, eventColdMigrate, "compute_prep_resize", "compute_resize_instance", "compute_finish_resize",
	},
	domain.ActionConfirmResize: {"compute_confirm_resize"},
	domain.ActionRevertResize:  {"compute_revert_resize", "compute_finish_revert_resize"},
	domain.ActionAttachShare:   {eventAllowShare},
	domain.ActionDetachShare:   {eventDenyShare},
	domain.ActionRebuild:       {eventRebuildServer, eventRebuild},
}

// successEvents lists, oldest first, the events Nova's conductor and compute
// services record while they perform the action.
func successEvents(server domain.Server, action string) []domain.ActionEvent {
	var names []string
	switch {
	case action == domain.ActionShelve && server.BootVolume != nil:
		names = []string{eventShelveOffload}
	case action == domain.ActionShelve:
		names = []string{eventShelveInstance}
	case action == domain.ActionUnshelve:
		if server.ShelvedImageID != "" {
			names = []string{eventImageInfo}
		}
		names = append(names, eventScheduling, eventUnshelve)
	case !server.Placed:
	case action == domain.ActionCreateImage:
		if server.BootVolume == nil {
			names = []string{"compute_snapshot_instance"}
		}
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

// finishHeldBuild records the outcome of a build that was held in BUILD.
func finishHeldBuild(record *serverRecord, rejection string) {
	index := slices.IndexFunc(record.actions, func(action domain.Action) bool {
		return action.Name == domain.ActionCreate
	})
	if index < 0 {
		return
	}
	action := &record.actions[index]
	if rejection != "" {
		action.Events = []domain.ActionEvent{{Name: eventScheduleBuild, Failure: rejection}}
		action.Message = "Error"
		return
	}
	action.Events = []domain.ActionEvent{{Name: eventBuild}}
}

func rescueImageFailure(serverID, imageID string) string {
	return fmt.Sprintf("Instance %s cannot be rescued: Driver Error: Image %s could not be found.", serverID, imageID)
}
