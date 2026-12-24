package compute

import "time"

const (
	ActionCreate           = "create"
	ActionDelete           = "delete"
	ActionRestore          = "restore"
	ActionStop             = "stop"
	ActionStart            = "start"
	ActionReboot           = "reboot"
	ActionPause            = "pause"
	ActionUnpause          = "unpause"
	ActionSuspend          = "suspend"
	ActionResume           = "resume"
	ActionLock             = "lock"
	ActionUnlock           = "unlock"
	ActionAttachVolume     = "attach_volume"
	ActionSwapVolume       = "swap_volume"
	ActionDetachVolume     = "detach_volume"
	ActionCreateImage      = "createImage"
	ActionResize           = "resize"
	ActionConfirmResize    = "confirmResize"
	ActionRevertResize     = "revertResize"
	ActionRebuild          = "rebuild"
	ActionAttachInterface  = "attach_interface"
	ActionDetachInterface  = "detach_interface"
	ActionShelve           = "shelve"
	ActionShelveOffload    = "shelveOffload"
	ActionUnshelve         = "unshelve"
	ActionRescue           = "rescue"
	ActionUnrescue         = "unrescue"
	ActionTriggerCrashDump = "trigger_crash_dump"
	ActionExtendVolume     = "extend_volume"
	ActionResetState       = "resetState"
	ActionChangePassword   = "changePassword"
	ActionCreateBackup     = "createBackup"
	ActionMigrate          = "migrate"
	ActionLiveMigrate      = "live-migration"
	ActionEvacuate         = "evacuate"
	ActionAttachShare      = "attach_share"
	ActionDetachShare      = "detach_share"
)

// Action is a server action record keyed by the request that started it.
type Action struct {
	Name      string
	ServerID  string
	RequestID string
	ProjectID string
	UserID    string
	StartTime time.Time
	UpdatedAt time.Time
	Message   string
	Events    []ActionEvent
}

func (a Action) Updated() time.Time {
	if a.UpdatedAt.IsZero() {
		return a.StartTime
	}
	return a.UpdatedAt
}

// ActionEvent is one step a Nova service recorded for an action. A step with
// a Failure ended in error.
type ActionEvent struct {
	Name    string
	Failure string
}
