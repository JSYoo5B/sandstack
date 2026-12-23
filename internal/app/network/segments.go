package network

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrSegmentNotFound = errors.New("segment not found")

type SegmentView struct {
	domain.Segment
	NetworkID string
}

type SegmentCreate struct {
	NetworkID       string
	NetworkType     string
	PhysicalNetwork *string
	SegmentationID  *int
	Name            *string
	Description     string
}

type SegmentUpdate struct {
	Name        *string
	SetName     bool
	Description *string
}

type SegmentListFilter struct {
	IDs              []string
	NetworkIDs       []string
	NetworkTypes     []string
	PhysicalNetworks []string
	SegmentationIDs  []string
	Names            []string
	Descriptions     []string
	Revisions        RevisionFilter
	Tags             TagFilter
}

func (f SegmentListFilter) matches(segment SegmentView) bool {
	among := func(values []string, value *string) bool {
		return len(values) == 0 || value != nil && slices.Contains(values, *value)
	}
	var segmentationID *string
	if segment.SegmentationID != nil {
		text := strconv.Itoa(*segment.SegmentationID)
		segmentationID = &text
	}
	return among(f.IDs, &segment.ID) && among(f.NetworkIDs, &segment.NetworkID) &&
		among(f.NetworkTypes, &segment.NetworkType) && among(f.PhysicalNetworks, segment.PhysicalNetwork) &&
		among(f.SegmentationIDs, segmentationID) && among(f.Names, segment.Name) &&
		among(f.Descriptions, &segment.Description) && f.Revisions.matches(segment.StandardAttributes) &&
		f.Tags.matches(segment.Tags)
}

// recordSegment gives a reserved segment its identity without drawing from the
// resource ID generator.
func (s *Service) recordSegment(segment domain.Segment) domain.Segment {
	segment.StandardAttributes = s.newStandardAttributes(0)
	sum := sha1.Sum(fmt.Appendf(nil, "segment:%d", segment.StandardAttrID))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	segment.ID = fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
	return segment
}

func (s *Service) recordSegments(segments []domain.Segment) []domain.Segment {
	for i := range segments {
		segments[i] = s.recordSegment(segments[i])
	}
	return segments
}

func (s *Service) segmentLocked(id string) (domain.Network, int, error) {
	for _, network := range s.networks {
		index := slices.IndexFunc(network.Segments, func(segment domain.Segment) bool { return segment.ID == id })
		if index >= 0 {
			return network, index, nil
		}
	}
	return domain.Network{}, 0, ErrSegmentNotFound
}

func segmentView(network domain.Network, index int) SegmentView {
	segment := network.Segments[index]
	segment.Tags = slices.Clone(segment.Tags)
	return SegmentView{Segment: segment, NetworkID: network.ID}
}

// CreateSegment keeps the network's current MTU, which a smaller segment MTU
// refuses.
func (s *Service) CreateSegment(request SegmentCreate) (SegmentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, ok := s.networks[request.NetworkID]
	if !ok {
		return SegmentView{}, ErrNetworkNotFound
	}
	requested, err := processProviderSegment(SegmentRequest{
		NetworkType: &request.NetworkType, PhysicalNetwork: request.PhysicalNetwork,
		SegmentationID: request.SegmentationID,
	})
	if err != nil {
		return SegmentView{}, err
	}
	segment, err := s.reserveProviderSegmentLocked(requested, nil)
	if err != nil {
		return SegmentView{}, err
	}
	segment.PhysicalNetwork = request.PhysicalNetwork
	mtu := network.MTU()
	network.Segments = append(slices.Clone(network.Segments), segment)
	if err := checkMaximumMTU(network, mtu); err != nil {
		return SegmentView{}, err
	}
	network.ConfiguredMTU = mtu
	segment = s.recordSegment(segment)
	segment.Name, segment.Description = request.Name, request.Description
	network.Segments[len(network.Segments)-1] = segment
	s.networks[network.ID] = network
	return segmentView(network, len(network.Segments)-1), nil
}

func (s *Service) GetSegment(id string) (SegmentView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, index, err := s.segmentLocked(id)
	if err != nil {
		return SegmentView{}, err
	}
	return segmentView(network, index), nil
}

func (s *Service) ListSegmentsPage(filter SegmentListFilter, options PageOptions) Page[SegmentView] {
	s.mu.RLock()
	var marker *SegmentView
	segments := []SegmentView{}
	for _, network := range s.networks {
		for index := range network.Segments {
			segment := segmentView(network, index)
			if options.Limit > 0 && segment.ID == options.Marker {
				found := segment
				marker = &found
			}
			if filter.matches(segment) {
				segments = append(segments, segment)
			}
		}
	}
	s.mu.RUnlock()

	return paginate(segments, options, marker, segmentSortFields,
		func(segment SegmentView) string { return segment.ID })
}

func (s *Service) UpdateSegment(id string, changes SegmentUpdate, ifMatch ...*RevisionMatch) (SegmentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, index, err := s.segmentLocked(id)
	if err != nil {
		return SegmentView{}, err
	}
	segment := network.Segments[index]
	if err := checkRevision(ifMatch, segment.StandardAttributes); err != nil {
		return SegmentView{}, err
	}
	before := segment
	if changes.SetName {
		segment.Name = changes.Name
	}
	if changes.Description != nil {
		segment.Description = *changes.Description
	}
	s.reviseIfChanged(before, segment, &segment.StandardAttributes)
	network.Segments = slices.Clone(network.Segments)
	network.Segments[index] = segment
	s.networks[network.ID] = network
	return segmentView(network, index), nil
}

func (s *Service) DeleteSegment(id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, index, err := s.segmentLocked(id)
	if err != nil {
		return err
	}
	if subnets := s.segmentSubnetsLocked(id); len(subnets) > 0 {
		return &SegmentInUseError{SubnetIDs: subnets}
	}
	if err := checkRevision(ifMatch, network.Segments[index].StandardAttributes); err != nil {
		return err
	}
	network.ConfiguredMTU = network.MTU()
	network.Segments = slices.Delete(slices.Clone(network.Segments), index, index+1)
	s.networks[network.ID] = network
	return nil
}
