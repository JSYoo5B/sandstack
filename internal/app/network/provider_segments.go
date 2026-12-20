package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrNoNetworkAvailable = errors.New("no tenant network segment is available")

func (s *Service) allocateTenantSegmentLocked() (domain.Segment, error) {
	used := make(map[int]struct{}, len(s.networks))
	for _, network := range s.networks {
		if network.Segment.NetworkType == domain.NetworkTypeGeneve {
			used[network.Segment.SegmentationID] = struct{}{}
		}
	}
	id, ok := domain.LowestFreeSegmentationID(used, domain.MinGeneveSegmentation, domain.MaxGeneveSegmentation)
	if !ok {
		return domain.Segment{}, ErrNoNetworkAvailable
	}
	return domain.GeneveSegment(id), nil
}
