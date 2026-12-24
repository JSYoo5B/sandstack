package baremetal

import (
	"slices"
	"time"
)

// Port is a network interface of a node.
type Port struct {
	ID        int
	UUID      string
	NodeUUID  string
	CreatedAt time.Time
	UpdatedAt *time.Time

	PortgroupUUID                string
	Address                      string
	Name                         *string
	Description                  *string
	Vendor                       *string
	Category                     *string
	PhysicalNetwork              *string
	PXEEnabled                   bool
	SmartNIC                     bool
	AvailableForDynamicPortgroup bool
	LocalLinkConnection          map[string]any
	Extra                        map[string]any
}

// Clone copies the port so that a caller cannot change the stored one.
func (p *Port) Clone() Port {
	copied := *p
	copied.LocalLinkConnection = CloneDocument(p.LocalLinkConnection)
	copied.Extra = CloneDocument(p.Extra)
	return copied
}

// Allocation states.
const (
	AllocationAllocating = "allocating"
	AllocationActive     = "active"
	AllocationError      = "error"
)

// Allocation reserves a node for an instance.
type Allocation struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Name           *string
	Owner          *string
	NodeUUID       string
	ResourceClass  *string
	CandidateNodes []string
	Traits         []string
	Extra          map[string]any
	State          string
	LastError      string
}

// Clone copies the allocation so that a caller cannot change the stored one.
func (a *Allocation) Clone() Allocation {
	copied := *a
	copied.CandidateNodes = slices.Clone(a.CandidateNodes)
	copied.Traits = slices.Clone(a.Traits)
	copied.Extra = CloneDocument(a.Extra)
	return copied
}
