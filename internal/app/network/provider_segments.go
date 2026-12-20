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
}

func (r ProviderRequest) set() bool {
	return r.NetworkType != nil || r.PhysicalNetwork != nil || r.SegmentationID != nil
}

type ProviderInputError struct{ Message string }

func (e *ProviderInputError) Error() string { return e.Message }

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

func (f ProviderFilter) matches(segment domain.Segment) bool {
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

func (s *Service) allocateTenantSegmentLocked() (domain.Segment, error) {
	id, ok := domain.LowestFreeSegmentationID(
		s.usedSegmentationIDsLocked(domain.NetworkTypeGeneve, ""),
		domain.MinGeneveSegmentation, domain.MaxGeneveSegmentation,
	)
	if !ok {
		return domain.Segment{}, ErrNoNetworkAvailable
	}
	return domain.GeneveSegment(id), nil
}

func (s *Service) usedSegmentationIDsLocked(networkType, physicalNetwork string) map[int]struct{} {
	used := make(map[int]struct{})
	for _, network := range s.networks {
		segment := network.Segment
		if segment.NetworkType == networkType && segment.SegmentationID != nil &&
			stringValue(segment.PhysicalNetwork) == physicalNetwork {
			used[*segment.SegmentationID] = struct{}{}
		}
	}
	return used
}

func (s *Service) networkSegmentLocked(request ProviderRequest) (domain.Segment, error) {
	if !request.set() {
		return s.allocateTenantSegmentLocked()
	}
	if request.NetworkType == nil {
		return domain.Segment{}, providerInput("network_type required")
	}
	segment := domain.Segment{
		NetworkType:     *request.NetworkType,
		PhysicalNetwork: request.PhysicalNetwork,
		SegmentationID:  request.SegmentationID,
	}
	if err := validateProviderSegment(segment); err != nil {
		return domain.Segment{}, err
	}
	return s.reserveProviderSegmentLocked(segment)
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

func (s *Service) reserveProviderSegmentLocked(segment domain.Segment) (domain.Segment, error) {
	switch segment.NetworkType {
	case domain.NetworkTypeFlat:
		for _, network := range s.networks {
			if network.Segment.NetworkType == domain.NetworkTypeFlat &&
				stringValue(network.Segment.PhysicalNetwork) == *segment.PhysicalNetwork {
				return domain.Segment{}, &FlatNetworkInUseError{PhysicalNetwork: *segment.PhysicalNetwork}
			}
		}
	case domain.NetworkTypeVLAN:
		if segment.SegmentationID == nil {
			return domain.Segment{}, ErrNoNetworkAvailable
		}
		if err := s.checkSegmentationIDLocked(segment); err != nil {
			return domain.Segment{}, err
		}
	case domain.NetworkTypeGeneve:
		if segment.SegmentationID == nil {
			return s.allocateTenantSegmentLocked()
		}
		physicalNetwork := ""
		segment.PhysicalNetwork = &physicalNetwork
		if err := s.checkSegmentationIDLocked(segment); err != nil {
			return domain.Segment{}, err
		}
	}
	return segment, nil
}

func (s *Service) checkSegmentationIDLocked(segment domain.Segment) error {
	physicalNetwork := stringValue(segment.PhysicalNetwork)
	used := s.usedSegmentationIDsLocked(segment.NetworkType, physicalNetwork)
	if _, taken := used[*segment.SegmentationID]; taken {
		return &SegmentationIDInUseError{
			NetworkType: segment.NetworkType, PhysicalNetwork: physicalNetwork,
			SegmentationID: *segment.SegmentationID,
		}
	}
	return nil
}

func (s *Service) updateProviderSegmentLocked(network domain.Network, request ProviderRequest) (domain.Segment, error) {
	current := network.Segment
	if request.NetworkType != nil && *request.NetworkType != current.NetworkType ||
		request.PhysicalNetwork != nil &&
			(current.PhysicalNetwork == nil || *request.PhysicalNetwork != *current.PhysicalNetwork) {
		return domain.Segment{}, providerInput(
			"Plugin does not support updating the following provider network attributes: %s",
			"provider:network_type, provider:physical_network",
		)
	}
	if request.SegmentationID == nil || *request.SegmentationID == 0 {
		return current, nil
	}
	if current.NetworkType != domain.NetworkTypeVLAN {
		return domain.Segment{}, providerInput("Only VLAN type networks can be updated.")
	}
	updated := current
	updated.SegmentationID = request.SegmentationID
	if err := validateProviderSegment(updated); err != nil {
		return domain.Segment{}, err
	}
	if err := s.checkSegmentationIDLocked(updated); err != nil {
		return domain.Segment{}, err
	}
	return updated, nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
