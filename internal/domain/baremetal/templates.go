package baremetal

import (
	"slices"
	"time"
)

// DeployTemplate adds steps to the deployment of the instances that ask for the
// trait after which it is named.
type DeployTemplate struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Name  string
	Steps []map[string]any
	Extra map[string]any
}

// Clone copies the template so that a caller cannot change the stored one.
func (t *DeployTemplate) Clone() DeployTemplate {
	copied := *t
	copied.Steps, copied.Extra = CloneSteps(t.Steps), CloneDocument(t.Extra)
	return copied
}

// Runbook is a list of steps that an administrator prepared for the cleaning or
// servicing of nodes.
type Runbook struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Name           string
	Description    *string
	Steps          []map[string]any
	Traits         []string
	Public         bool
	Owner          *string
	DisableRamdisk bool
	Extra          map[string]any
}

// Clone copies the runbook so that a caller cannot change the stored one.
func (r *Runbook) Clone() Runbook {
	copied := *r
	copied.Steps, copied.Extra = CloneSteps(r.Steps), CloneDocument(r.Extra)
	copied.Traits = slices.Clone(r.Traits)
	return copied
}

// CloneSteps copies steps with their arguments.
func CloneSteps(steps []map[string]any) []map[string]any {
	copied := make([]map[string]any, len(steps))
	for i, step := range steps {
		copied[i] = CloneDocument(step)
	}
	return copied
}

// InspectionRule changes what an inspection found.
type InspectionRule struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Description *string
	Phase       *string
	Priority    int
	Sensitive   bool
	Actions     []any
	Conditions  []any
}

// Clone copies the rule so that a caller cannot change the stored one.
func (r *InspectionRule) Clone() InspectionRule {
	copied := *r
	copied.Actions, _ = CloneValue(r.Actions).([]any)
	copied.Conditions, _ = CloneValue(r.Conditions).([]any)
	return copied
}
