package network

const (
	NetworkTypeFlat       = "flat"
	NetworkTypeGeneve     = "geneve"
	PublicPhysicalNetwork = "public"
	MinGeneveSegmentation = 1
	MaxGeneveSegmentation = 65536
)

type Segment struct {
	NetworkType     string
	PhysicalNetwork string
	SegmentationID  int
}

func ExternalSegment() Segment {
	return Segment{NetworkType: NetworkTypeFlat, PhysicalNetwork: PublicPhysicalNetwork}
}

func GeneveSegment(segmentationID int) Segment {
	return Segment{NetworkType: NetworkTypeGeneve, SegmentationID: segmentationID}
}

func LowestFreeSegmentationID(used map[int]struct{}, minimum, maximum int) (int, bool) {
	for id := minimum; id <= maximum; id++ {
		if _, taken := used[id]; !taken {
			return id, true
		}
	}
	return 0, false
}
