package network

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrNoNetworkAvailable = errors.New("no tenant network segment is available")

var (
	flatPhysicalNetworks = []string{domain.PublicPhysicalNetwork}
	vlanPhysicalNetworks = []string{domain.PublicPhysicalNetwork}
)

type ProviderRequest struct {
	NetworkType     *string
	PhysicalNetwork *string
	SegmentationID  *int
	Segments        []SegmentRequest
	SegmentsSet     bool
}

type SegmentRequest struct {
	NetworkType     *string
	PhysicalNetwork *string
	SegmentationID  *int
}

func (r ProviderRequest) set() bool {
	return r.NetworkType != nil || r.PhysicalNetwork != nil || r.SegmentationID != nil
}

type ProviderInputError struct{ Message string }

func (e *ProviderInputError) Error() string { return e.Message }

type MultiProviderError struct{ Kind, Message string }

func (e *MultiProviderError) Error() string { return e.Message }

func providerInput(format string, args ...any) error {
	return &ProviderInputError{Message: fmt.Sprintf(format, args...)}
}

type FlatNetworkInUseError struct{ PhysicalNetwork string }

func (e *FlatNetworkInUseError) Error() string {
	return "flat network " + e.PhysicalNetwork + " is in use"
}

type SegmentationIDInUseError struct {
	NetworkType     string
	PhysicalNetwork string
	SegmentationID  int
}

func (e *SegmentationIDInUseError) Error() string {
	return e.NetworkType + " segment " + strconv.Itoa(e.SegmentationID) + " is in use"
}

type ProviderFilter struct {
	NetworkTypes     []string
	PhysicalNetworks []string
	SegmentationIDs  []string
}

func (f ProviderFilter) matches(segments []domain.Segment) bool {
	if len(f.NetworkTypes) == 0 && len(f.PhysicalNetworks) == 0 && len(f.SegmentationIDs) == 0 {
		return true
	}
	return slices.ContainsFunc(segments, f.matchesSegment)
}

func (f ProviderFilter) matchesSegment(segment domain.Segment) bool {
	if len(f.NetworkTypes) > 0 && !slices.Contains(f.NetworkTypes, segment.NetworkType) {
		return false
	}
	if len(f.PhysicalNetworks) > 0 &&
		(segment.PhysicalNetwork == nil || !slices.Contains(f.PhysicalNetworks, *segment.PhysicalNetwork)) {
		return false
	}
	return len(f.SegmentationIDs) == 0 ||
		segment.SegmentationID != nil && slices.Contains(f.SegmentationIDs, strconv.Itoa(*segment.SegmentationID))
}

func (s *Service) heldSegmentsLocked(pending []domain.Segment) []domain.Segment {
	held := slices.Clone(pending)
	for _, network := range s.networks {
		held = append(held, network.Segments...)
	}
	return held
}

func (s *Service) allocateTenantSegmentLocked(pending []domain.Segment) (domain.Segment, error) {
	id, ok := domain.LowestFreeSegmentationID(
		usedSegmentationIDs(s.heldSegmentsLocked(pending), domain.NetworkTypeGeneve, ""),
		domain.MinGeneveSegmentation, domain.MaxGeneveSegmentation,
	)
	if !ok {
		return domain.Segment{}, ErrNoNetworkAvailable
	}
	return domain.GeneveSegment(id), nil
}

func usedSegmentationIDs(segments []domain.Segment, networkType, physicalNetwork string) map[int]struct{} {
	used := make(map[int]struct{})
	for _, segment := range segments {
		if segment.NetworkType == networkType && segment.SegmentationID != nil &&
			stringValue(segment.PhysicalNetwork) == physicalNetwork {
			used[*segment.SegmentationID] = struct{}{}
		}
	}
	return used
}

func (s *Service) networkSegmentsLocked(request ProviderRequest) ([]domain.Segment, error) {
	var requested []domain.Segment
	switch {
	case request.NetworkType != nil || request.PhysicalNetwork != nil || request.SegmentationID != nil:
		if request.SegmentsSet {
			return nil, &MultiProviderError{
				Kind: "SegmentsSetInConjunctionWithProviders", Message: "Segments and provider values cannot both be set.",
			}
		}
		segment, err := processProviderSegment(SegmentRequest{
			NetworkType: request.NetworkType, PhysicalNetwork: request.PhysicalNetwork,
			SegmentationID: request.SegmentationID,
		})
		if err != nil {
			return nil, err
		}
		requested = []domain.Segment{segment}
	case request.SegmentsSet:
		for _, entry := range request.Segments {
			segment, err := processProviderSegment(entry)
			if err != nil {
				return nil, err
			}
			requested = append(requested, segment)
		}
		if err := checkDuplicateSegments(requested); err != nil {
			return nil, err
		}
	}
	if len(requested) == 0 {
		segment, err := s.allocateTenantSegmentLocked(nil)
		if err != nil {
			return nil, err
		}
		return []domain.Segment{segment}, nil
	}
	reserved := make([]domain.Segment, 0, len(requested))
	for _, segment := range requested {
		segment, err := s.reserveProviderSegmentLocked(segment, reserved)
		if err != nil {
			return nil, err
		}
		reserved = append(reserved, segment)
	}
	return reserved, nil
}

func processProviderSegment(request SegmentRequest) (domain.Segment, error) {
	if request.NetworkType == nil {
		return domain.Segment{}, providerInput("network_type required")
	}
	segment := domain.Segment{
		NetworkType:     *request.NetworkType,
		PhysicalNetwork: request.PhysicalNetwork,
		SegmentationID:  request.SegmentationID,
	}
	return segment, validateProviderSegment(segment)
}

func checkDuplicateSegments(segments []domain.Segment) error {
	var complete []domain.Segment
	for _, segment := range segments {
		if segment.Partial() {
			continue
		}
		if slices.ContainsFunc(complete, segment.Equal) {
			return &MultiProviderError{
				Kind: "SegmentsContainDuplicateEntry", Message: "Duplicate segment entry in request.",
			}
		}
		complete = append(complete, segment)
	}
	return nil
}

func validateProviderSegment(segment domain.Segment) error {
	physicalNetwork := stringValue(segment.PhysicalNetwork)
	segmentationSet := segment.SegmentationID != nil && *segment.SegmentationID != 0
	switch segment.NetworkType {
	case domain.NetworkTypeLocal:
		if physicalNetwork != "" {
			return providerInput("physical_network prohibited for local provider network")
		}
		if segmentationSet {
			return providerInput("segmentation_id prohibited for local provider network")
		}
	case domain.NetworkTypeFlat:
		if physicalNetwork == "" {
			return providerInput("physical_network required for flat provider network")
		}
		if !slices.Contains(flatPhysicalNetworks, physicalNetwork) {
			return providerInput("physical_network '%s' unknown for flat provider network", physicalNetwork)
		}
		if segmentationSet {
			return providerInput("segmentation_id prohibited for flat provider network")
		}
	case domain.NetworkTypeVLAN:
		if physicalNetwork != "" {
			if !slices.Contains(vlanPhysicalNetworks, physicalNetwork) {
				return providerInput("physical_network '%s' unknown for VLAN provider network", physicalNetwork)
			}
			if segment.SegmentationID != nil &&
				(*segment.SegmentationID < domain.MinVLANTag || *segment.SegmentationID > domain.MaxVLANTag) {
				return providerInput("segmentation_id out of range (%d through %d)", domain.MinVLANTag, domain.MaxVLANTag)
			}
		} else if segment.SegmentationID != nil {
			return providerInput("segmentation_id requires physical_network for VLAN provider network")
		}
	case domain.NetworkTypeGeneve:
		if physicalNetwork != "" {
			return providerInput("provider:physical_network specified for geneve network")
		}
	default:
		return providerInput("network_type value '%s' not supported", segment.NetworkType)
	}
	return nil
}

func (s *Service) reserveProviderSegmentLocked(segment domain.Segment, pending []domain.Segment) (domain.Segment, error) {
	held := s.heldSegmentsLocked(pending)
	switch segment.NetworkType {
	case domain.NetworkTypeFlat:
		for _, other := range held {
			if other.NetworkType == domain.NetworkTypeFlat &&
				stringValue(other.PhysicalNetwork) == *segment.PhysicalNetwork {
				return domain.Segment{}, &FlatNetworkInUseError{PhysicalNetwork: *segment.PhysicalNetwork}
			}
		}
	case domain.NetworkTypeVLAN:
		if segment.SegmentationID == nil {
			return domain.Segment{}, ErrNoNetworkAvailable
		}
		if err := checkSegmentationID(held, segment); err != nil {
			return domain.Segment{}, err
		}
	case domain.NetworkTypeGeneve:
		if segment.SegmentationID == nil {
			return s.allocateTenantSegmentLocked(pending)
		}
		physicalNetwork := ""
		segment.PhysicalNetwork = &physicalNetwork
		if err := checkSegmentationID(held, segment); err != nil {
			return domain.Segment{}, err
		}
	}
	return segment, nil
}

func checkSegmentationID(held []domain.Segment, segment domain.Segment) error {
	physicalNetwork := stringValue(segment.PhysicalNetwork)
	used := usedSegmentationIDs(held, segment.NetworkType, physicalNetwork)
	if _, taken := used[*segment.SegmentationID]; taken {
		return &SegmentationIDInUseError{
			NetworkType: segment.NetworkType, PhysicalNetwork: physicalNetwork,
			SegmentationID: *segment.SegmentationID,
		}
	}
	return nil
}

func (s *Service) updateProviderSegmentsLocked(network domain.Network, request ProviderRequest) ([]domain.Segment, error) {
	segments := network.Segments
	if request.NetworkType != nil || request.PhysicalNetwork != nil {
		if len(segments) != 1 || request.NetworkType != nil && *request.NetworkType != segments[0].NetworkType ||
			request.PhysicalNetwork != nil &&
				(segments[0].PhysicalNetwork == nil || *request.PhysicalNetwork != *segments[0].PhysicalNetwork) {
			return nil, providerInput(
				"Plugin does not support updating the following provider network attributes: %s",
				"provider:network_type, provider:physical_network",
			)
		}
	}
	if request.SegmentationID == nil || *request.SegmentationID == 0 {
		return segments, nil
	}
	if len(segments) != 1 {
		return nil, providerInput(
			"Provider network attributes can be updated only in provider networks with a single segment.")
	}
	current := segments[0]
	if current.NetworkType != domain.NetworkTypeVLAN {
		return nil, providerInput("Only VLAN type networks can be updated.")
	}
	updated := current
	updated.SegmentationID = request.SegmentationID
	s.reviseIfChanged(current, updated, &updated.StandardAttributes)
	if err := validateProviderSegment(updated); err != nil {
		return nil, err
	}
	if err := checkSegmentationID(s.heldSegmentsLocked(nil), updated); err != nil {
		return nil, err
	}
	return []domain.Segment{updated}, nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
