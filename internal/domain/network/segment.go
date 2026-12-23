package network

const (
	NetworkTypeLocal      = "local"
	NetworkTypeFlat       = "flat"
	NetworkTypeVLAN       = "vlan"
	NetworkTypeGeneve     = "geneve"
	PublicPhysicalNetwork = "public"
	MinGeneveSegmentation = 1
	MaxGeneveSegmentation = 65536
	MinVLANTag            = 1
	MaxVLANTag            = 4094
)

type Segment struct {
	StandardAttributes
	ID              string
	Name            *string
	Description     string
	Tags            []string
	NetworkType     string
	PhysicalNetwork *string
	SegmentationID  *int
}

func ExternalSegment() Segment {
	physicalNetwork := PublicPhysicalNetwork
	return Segment{NetworkType: NetworkTypeFlat, PhysicalNetwork: &physicalNetwork}
}

func GeneveSegment(segmentationID int) Segment {
	physicalNetwork := ""
	return Segment{NetworkType: NetworkTypeGeneve, PhysicalNetwork: &physicalNetwork, SegmentationID: &segmentationID}
}

func (s Segment) MTU() int {
	switch s.NetworkType {
	case NetworkTypeGeneve:
		return TenantNetworkMTU
	case NetworkTypeLocal:
		return 0
	}
	return ExternalNetworkMTU
}

func (s Segment) Partial() bool {
	switch s.NetworkType {
	case NetworkTypeVLAN, NetworkTypeGeneve:
		return s.SegmentationID == nil
	}
	return false
}

func (s Segment) Equal(other Segment) bool {
	return s.NetworkType == other.NetworkType &&
		equalPointer(s.PhysicalNetwork, other.PhysicalNetwork) &&
		equalPointer(s.SegmentationID, other.SegmentationID)
}

func equalPointer[T comparable](left, right *T) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func LowestFreeSegmentationID(used map[int]struct{}, minimum, maximum int) (int, bool) {
	for id := minimum; id <= maximum; id++ {
		if _, taken := used[id]; !taken {
			return id, true
		}
	}
	return 0, false
}
