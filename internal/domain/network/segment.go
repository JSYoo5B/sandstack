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
	if s.NetworkType == NetworkTypeGeneve {
		return TenantNetworkMTU
	}
	return ExternalNetworkMTU
}

func LowestFreeSegmentationID(used map[int]struct{}, minimum, maximum int) (int, bool) {
	for id := minimum; id <= maximum; id++ {
		if _, taken := used[id]; !taken {
			return id, true
		}
	}
	return 0, false
}
