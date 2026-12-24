package baremetal

import "time"

// Portgroup bonds ports of one node.
type Portgroup struct {
	ID        int
	UUID      string
	NodeUUID  string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Address                  *string
	Name                     *string
	Mode                     *string
	Category                 *string
	PhysicalNetwork          *string
	StandalonePortsSupported bool
	Properties               map[string]any
	Extra                    map[string]any
}

// Clone copies the port group so that a caller cannot change the stored one.
func (p *Portgroup) Clone() Portgroup {
	copied := *p
	copied.Properties, copied.Extra = CloneDocument(p.Properties), CloneDocument(p.Extra)
	return copied
}

// Chassis is an enclosure that nodes are said to be in.
type Chassis struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Description *string
	Extra       map[string]any
}

// Clone copies the chassis so that a caller cannot change the stored one.
func (c *Chassis) Clone() Chassis {
	copied := *c
	copied.Extra = CloneDocument(c.Extra)
	return copied
}

// Event is one record in the history of a node.
type Event struct {
	ID        int
	UUID      string
	CreatedAt time.Time

	Failed               bool
	Type                 string
	Message              string
	UserID               string
	ProvisionState       string
	TargetProvisionState string
	// Seconds counts from the last change of the provision state, if any.
	Seconds *int
}
