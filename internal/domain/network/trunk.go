package network

const (
	TrunkStatusDown      = "DOWN"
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

type SubPort struct {
	PortID           string
	SegmentationType string
	SegmentationID   int
}
