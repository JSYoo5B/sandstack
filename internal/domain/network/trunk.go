package network

const (
	TrunkStatusDown      = "DOWN"
	TrunkStatusActive    = "ACTIVE"
	TrunkStatusError     = "ERROR"
	SegmentationTypeVLAN = "vlan"
	// SegmentationTypeInherit takes the segmentation of the subport's network.
	SegmentationTypeInherit = "inherit"
)

type Trunk struct {
	ID          string
	ProjectID   string
	PortID      string
	Name        string
	Description string
	Status      string
	AdminDown   bool
	SubPorts    []SubPort
	Tags        []string
	StandardAttributes
}

// TrunkDetails describes the trunk that a parent port carries.
type TrunkDetails struct {
	TrunkID  string
	SubPorts []TrunkDetailsSubPort
}

type TrunkDetailsSubPort struct {
	SubPort
	MACAddress string
}

type SubPort struct {
	PortID           string
	SegmentationType string
	SegmentationID   int
}
