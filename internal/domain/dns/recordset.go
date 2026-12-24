package dns

import (
	"slices"
	"time"
)

type Record struct {
	Data    string
	Status  Status
	Action  Action
	Managed bool
	// FloatingIP is set for a record that names a floating IP.
	FloatingIP *FloatingIPOwner
}

type RecordSet struct {
	ID          string
	ZoneID      string
	ZoneName    string
	ProjectID   string
	Name        string
	Type        string
	TTL         *int64
	Description *string
	Records     []Record
	Version     int
	CreatedAt   time.Time
	UpdatedAt   *time.Time
}

func (r RecordSet) Clone() RecordSet {
	r.Records = slices.Clone(r.Records)
	return r
}

func (r *RecordSet) Touch(now time.Time) {
	r.Version++
	r.UpdatedAt = &now
}

// Begin marks every record as changed by an unapplied action.
func (r *RecordSet) Begin(action Action) {
	for i := range r.Records {
		r.Records[i].Action = action
		r.Records[i].Status = StatusPending
	}
}

// Finish applies the outcome of the zone's change to every record.
func (r *RecordSet) Finish(succeeded bool) {
	for i, record := range r.Records {
		r.Records[i].Status, r.Records[i].Action = finish(record.Status, record.Action, succeeded)
	}
}

// Status is the worst status among the records.
func (r RecordSet) Status() Status {
	worst := StatusActive
	for _, record := range r.Records {
		switch record.Status {
		case StatusError:
			return StatusError
		case StatusPending:
			worst = StatusPending
		}
	}
	return worst
}

// Action is the records' common action, or UPDATE when they differ.
func (r RecordSet) Action() Action {
	if len(r.Records) == 0 {
		return ActionNone
	}
	first := r.Records[0].Action
	for _, record := range r.Records[1:] {
		if record.Action != first {
			return ActionUpdate
		}
	}
	return first
}

func (r RecordSet) Managed() bool {
	return slices.ContainsFunc(r.Records, func(record Record) bool { return record.Managed })
}
