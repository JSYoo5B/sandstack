package network

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const MaxSubPortsPerTrunk = 128

// TrunkError is a refusal that Neutron reports under an exception name.
type TrunkError struct {
	Kind    string
	Message string
}

func (e *TrunkError) Error() string { return e.Message }

func trunkError(kind, format string, args ...any) error {
	return &TrunkError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func invalidSubPort(format string, args ...any) error {
	return trunkError("InvalidInput", "Invalid input for operation: "+format+".", args...)
}

// SubPortRequest is a subport that passed the request shape checks. A nil
// pointer marks an attribute the request does not carry.
type SubPortRequest struct {
	PortID           string
	SegmentationType *string
	SegmentationID   *int
	// InvalidID is the text of a segmentation ID that is not an integer.
	InvalidID *string
	// Text is the request entry as Neutron prints it.
	Text string
}

type TrunkCreate struct {
	PortID      string
	Name        string
	Description string
	AdminDown   bool
	SubPorts    []SubPortRequest
}

type TrunkUpdate struct {
	Name         *string
	Description  *string
	AdminStateUp *bool
}

// TrunkCaller is the project whose ports a request can use.
type TrunkCaller struct {
	ProjectID   string
	AllProjects bool
}

type TrunkListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	Revisions    RevisionFilter
	PortIDs      []string
	Statuses     []string
	AdminStates  []bool
	ProjectIDs   []string
	TenantIDs    []string
	Tags         TagFilter
	AllProjects  bool
}

func (f TrunkListFilter) matches(trunk domain.Trunk) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, trunk.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, trunk.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, trunk.Description)) &&
		f.Revisions.matches(trunk.StandardAttributes) &&
		(len(f.PortIDs) == 0 || slices.Contains(f.PortIDs, trunk.PortID)) &&
		(len(f.Statuses) == 0 || slices.Contains(f.Statuses, trunk.Status)) &&
		(len(f.AdminStates) == 0 || slices.Contains(f.AdminStates, !trunk.AdminDown)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, trunk.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, trunk.ProjectID)) &&
		f.Tags.matches(trunk.Tags)
}

func cloneTrunk(trunk domain.Trunk) domain.Trunk {
	trunk.SubPorts = slices.Clone(trunk.SubPorts)
	trunk.Tags = slices.Clone(trunk.Tags)
	return trunk
}

func (s *Service) ownedTrunk(projectID, id string) (domain.Trunk, error) {
	trunk, ok := s.trunks[id]
	if !ok || trunk.ProjectID != projectID {
		return domain.Trunk{}, trunkError("TrunkNotFound", "Trunk %s could not be found.", id)
	}
	return cloneTrunk(trunk), nil
}

func (s *Service) manageableTrunk(projectID, id string) (domain.Trunk, error) {
	trunk, err := s.ownedTrunk(projectID, id)
	if err != nil {
		return domain.Trunk{}, err
	}
	if trunk.AdminDown {
		return domain.Trunk{}, trunkError("TrunkDisabled", "Trunk %s is currently disabled.", id)
	}
	return trunk, nil
}

func (s *Service) visiblePort(caller TrunkCaller, id string) (domain.Port, error) {
	port, ok := s.ports[id]
	if !ok || !s.portVisibleLocked(Caller{ProjectID: caller.ProjectID, Admin: caller.AllProjects}, port) {
		return domain.Port{}, trunkError("PortNotFound", "Port %s could not be found.", id)
	}
	return port, nil
}

func (s *Service) subPortTrunk(portID string) (string, bool) {
	for id, trunk := range s.trunks {
		if slices.ContainsFunc(trunk.SubPorts, func(subPort domain.SubPort) bool { return subPort.PortID == portID }) {
			return id, true
		}
	}
	return "", false
}

func (s *Service) parentPortTrunk(portID string) (string, bool) {
	for id, trunk := range s.trunks {
		if trunk.PortID == portID {
			return id, true
		}
	}
	return "", false
}

// trunkPortDeletion refuses the deletion of a port that a trunk uses.
func (s *Service) trunkPortDeletion(portID string) error {
	if id, found := s.subPortTrunk(portID); found {
		return trunkError("PortInUseAsSubPort", "Port %s is currently a subport for trunk %s.", portID, id)
	}
	if id, found := s.parentPortTrunk(portID); found {
		return trunkError("PortInUseAsTrunkParent", "Port %s is currently a parent port for trunk %s.", portID, id)
	}
	return nil
}

// trunkCandidate returns the port that joins a trunk. Neutron finds the subports
// of every project but only the trunks of the caller's own, so the parent port
// of a trunk that the caller cannot see is reported as missing.
func (s *Service) trunkCandidate(caller TrunkCaller, portID string) (domain.Port, error) {
	if _, found := s.subPortTrunk(portID); found {
		return domain.Port{}, trunkError("TrunkPortInUse", "Port %s is in use by another trunk.", portID)
	}
	id, parent := s.parentPortTrunk(portID)
	if parent && s.trunks[id].ProjectID == caller.ProjectID {
		return domain.Port{}, parentPortInUse(portID)
	}
	port, err := s.visiblePort(caller, portID)
	if err == nil && parent {
		err = parentPortInUse(portID)
	}
	return port, err
}

func parentPortInUse(portID string) error {
	return trunkError("ParentPortInUse",
		"Port %s is currently in use and is not eligible for use as a parent port.", portID)
}

// inheritSegmentation replaces each inherit entry with the segmentation of the
// network that holds the subport.
func (s *Service) inheritSegmentation(caller TrunkCaller, requests []SubPortRequest) []SubPortRequest {
	resolved := slices.Clone(requests)
	for i, request := range resolved {
		if request.SegmentationType == nil || *request.SegmentationType != domain.SegmentationTypeInherit {
			continue
		}
		port, err := s.visiblePort(caller, request.PortID)
		if err != nil {
			continue
		}
		segments := s.networks[port.NetworkID].Segments
		if len(segments) == 0 {
			continue
		}
		segmentationType := segments[0].NetworkType
		resolved[i] = SubPortRequest{
			PortID: request.PortID, SegmentationType: &segmentationType,
			SegmentationID: segments[0].SegmentationID,
		}
		if segments[0].SegmentationID == nil {
			none := "None"
			resolved[i].InvalidID = &none
		}
	}
	return resolved
}

func (s *Service) validateSubPorts(
	caller TrunkCaller, parentID string, requests []SubPortRequest,
) ([]domain.SubPort, error) {
	parentMTU := 0
	if parent, err := s.visiblePort(caller, parentID); err == nil {
		parentMTU = s.networks[parent.NetworkID].MTU()
	}
	subPorts := make([]domain.SubPort, 0, len(requests))
	for _, request := range s.inheritSegmentation(caller, requests) {
		if request.PortID == parentID {
			return nil, parentPortInUse(request.PortID)
		}
		if port, err := s.visiblePort(caller, request.PortID); err == nil && parentMTU > 0 {
			if mtu := s.networks[port.NetworkID].MTU(); mtu > parentMTU {
				return nil, trunkError("SubPortMtuGreaterThanTrunkPortMtu",
					"MTU %d of subport %s cannot be greater than MTU %d of trunk %s.",
					mtu, request.PortID, parentMTU, parentID)
			}
		}
		if request.SegmentationType == nil || (request.SegmentationID == nil && request.InvalidID == nil) {
			return nil, invalidSubPort("Invalid subport details '%s': missing segmentation information. "+
				"Must specify both segmentation_id and segmentation_type", request.Text)
		}
		if request.InvalidID != nil {
			return nil, invalidSubPort(
				"Invalid subport details: segmentation_id '%s' is not an integer", *request.InvalidID)
		}
		if *request.SegmentationType != domain.SegmentationTypeVLAN {
			return nil, invalidSubPort("Unknown segmentation_type '%s'", *request.SegmentationType)
		}
		if id := *request.SegmentationID; id < domain.MinVLANTag || id > domain.MaxVLANTag {
			return nil, invalidSubPort("Segmentation ID '%s' is not in range", strconv.Itoa(id))
		}
		port, err := s.trunkCandidate(caller, request.PortID)
		if err != nil {
			return nil, err
		}
		if port.DeviceID != "" {
			return nil, trunkError("PortInUse", "Unable to complete operation on port %s for network %s. "+
				"Port already has an attached device %s.", port.ID, port.NetworkID, port.DeviceID)
		}
		subPorts = append(subPorts, domain.SubPort{
			PortID: request.PortID, SegmentationType: *request.SegmentationType,
			SegmentationID: *request.SegmentationID,
		})
	}
	return subPorts, nil
}

// appendSubPorts enforces that a segmentation is used once on a trunk.
func appendSubPorts(trunk domain.Trunk, added []domain.SubPort) ([]domain.SubPort, error) {
	subPorts := slices.Clone(trunk.SubPorts)
	for _, subPort := range added {
		for _, existing := range subPorts {
			if existing.SegmentationType == subPort.SegmentationType &&
				existing.SegmentationID == subPort.SegmentationID {
				return nil, trunkError("DuplicateSubPort",
					"segmentation_type %s and segmentation_id %d already in use on trunk %s.",
					subPort.SegmentationType, subPort.SegmentationID, trunk.ID)
			}
		}
		subPorts = append(subPorts, subPort)
	}
	return subPorts, nil
}

func checkSubPortLimit(trunkID string, requested int) error {
	if requested > MaxSubPortsPerTrunk {
		return trunkError("TooManySubPorts", "Trunk %s cannot have more than %d subports, %d requested.",
			trunkID, MaxSubPortsPerTrunk, requested)
	}
	return nil
}

func (s *Service) CreateTrunk(owner string, caller TrunkCaller, request TrunkCreate) (domain.Trunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createTrunkLocked(owner, caller, request)
}

func (s *Service) createTrunkLocked(owner string, caller TrunkCaller, request TrunkCreate) (domain.Trunk, error) {
	if err := s.checkTrunkQuotaLocked(owner); err != nil {
		return domain.Trunk{}, err
	}
	if err := checkSubPortLimit("new", len(request.SubPorts)); err != nil {
		return domain.Trunk{}, err
	}
	if _, err := s.trunkCandidate(caller, request.PortID); err != nil {
		return domain.Trunk{}, err
	}
	validated, err := s.validateSubPorts(caller, request.PortID, request.SubPorts)
	if err != nil {
		return domain.Trunk{}, err
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.Trunk{}, err
	}
	trunk := domain.Trunk{
		ID: id, ProjectID: owner, PortID: request.PortID, Name: request.Name,
		Description: request.Description, Status: domain.TrunkStatusDown, AdminDown: request.AdminDown,
	}
	trunk.SubPorts, err = appendSubPorts(trunk, validated)
	if err != nil {
		return domain.Trunk{}, err
	}
	trunk.StandardAttributes = s.newStandardAttributes(0)
	if s.trunkHandled(trunk.PortID) {
		s.setSubPorts(trunk.PortID, trunk.SubPorts)
		trunk.Status = domain.TrunkStatusActive
		s.revise(&trunk.StandardAttributes)
	}
	s.trunks[id] = trunk
	return cloneTrunk(trunk), nil
}

func (s *Service) GetTrunk(projectID, id string) (domain.Trunk, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.ownedTrunk(projectID, id)
}

func (s *Service) TrunkTarget(id string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	trunk, found := s.trunks[id]
	if !found {
		return nil, false
	}
	return ownerTarget(trunk.ID, trunk.ProjectID), true
}

// PortTrunkDetails reports the trunk of a parent port.
func (s *Service) PortTrunkDetails(portID string) (domain.TrunkDetails, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	id, found := s.parentPortTrunk(portID)
	if !found {
		return domain.TrunkDetails{}, false
	}
	details := domain.TrunkDetails{TrunkID: id}
	for _, subPort := range s.trunks[id].SubPorts {
		details.SubPorts = append(details.SubPorts, domain.TrunkDetailsSubPort{
			SubPort: subPort, MACAddress: s.ports[subPort.PortID].MACAddress,
		})
	}
	return details, true
}

func (s *Service) ListTrunksPage(
	projectID string, filter TrunkListFilter, options PageOptions,
) Page[domain.Trunk] {
	s.mu.RLock()
	var marker *domain.Trunk
	if trunk, ok := s.trunks[options.Marker]; ok && options.Limit > 0 &&
		(filter.AllProjects || trunk.ProjectID == projectID) {
		marker = &trunk
	}
	trunks := []domain.Trunk{}
	for _, stored := range s.trunks {
		trunk := cloneTrunk(stored)
		if (filter.AllProjects || trunk.ProjectID == projectID) && filter.matches(trunk) {
			trunks = append(trunks, trunk)
		}
	}
	s.mu.RUnlock()

	return paginate(trunks, options, marker, trunkSortFields,
		func(trunk domain.Trunk) string { return trunk.ID })
}

func (s *Service) UpdateTrunk(projectID, id string, changes TrunkUpdate, ifMatch ...*RevisionMatch) (domain.Trunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trunk, err := s.ownedTrunk(projectID, id)
	if err != nil {
		return domain.Trunk{}, err
	}
	before := cloneTrunk(trunk)
	if changes.Name != nil {
		trunk.Name = *changes.Name
	}
	if changes.Description != nil {
		trunk.Description = *changes.Description
	}
	if changes.AdminStateUp != nil {
		trunk.AdminDown = !*changes.AdminStateUp
	}
	if err := checkRevision(ifMatch, before.StandardAttributes); err != nil {
		return domain.Trunk{}, err
	}
	s.reviseIfChanged(before, trunk, &trunk.StandardAttributes)
	s.trunks[id] = trunk
	return cloneTrunk(trunk), nil
}

func (s *Service) DeleteTrunk(projectID, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	trunk, err := s.manageableTrunk(projectID, id)
	if err != nil {
		return err
	}
	if err := checkRevision(ifMatch, trunk.StandardAttributes); err != nil {
		return err
	}
	portIDs := make([]string, 0, len(trunk.SubPorts))
	for _, subPort := range trunk.SubPorts {
		portIDs = append(portIDs, subPort.PortID)
	}
	s.unsetSubPorts(portIDs)
	delete(s.trunks, id)
	return nil
}

// AddSubPorts validates the request before it checks the trunk's state, as the
// trunk plugin does.
func (s *Service) AddSubPorts(
	projectID, id string, caller TrunkCaller, requests []SubPortRequest,
	ifMatch ...*RevisionMatch,
) (domain.Trunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trunk, err := s.ownedTrunk(projectID, id)
	if err != nil {
		return domain.Trunk{}, err
	}
	validated, err := s.validateSubPorts(caller, trunk.PortID, requests)
	if err != nil {
		return domain.Trunk{}, err
	}
	if _, err := s.manageableTrunk(projectID, id); err != nil {
		return domain.Trunk{}, err
	}
	before := cloneTrunk(trunk)
	trunk.SubPorts, err = appendSubPorts(trunk, validated)
	if err != nil {
		return domain.Trunk{}, err
	}
	if err := checkRevision(ifMatch, before.StandardAttributes); err != nil {
		return domain.Trunk{}, err
	}
	s.takeTrunkDown(&trunk)
	response := cloneTrunk(trunk)
	if len(validated) > 0 && s.trunkHandled(trunk.PortID) {
		s.setSubPorts(trunk.PortID, validated)
		trunk.Status = domain.TrunkStatusActive
		s.revise(&trunk.StandardAttributes)
	}
	s.trunks[id] = trunk
	return response, nil
}

// takeTrunkDown marks the trunk DOWN while its subports change. The subports do
// not revise their trunk, so only the change of status does.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/plugin.py#L342-L457
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/models.py#L55-L81
func (s *Service) takeTrunkDown(trunk *domain.Trunk) {
	if trunk.Status != domain.TrunkStatusDown {
		trunk.Status = domain.TrunkStatusDown
		s.revise(&trunk.StandardAttributes)
	}
}

// CheckSubPortLimit reports whether the trunk can take more entries.
func (s *Service) CheckSubPortLimit(projectID, id string, added int) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	trunk, err := s.ownedTrunk(projectID, id)
	if err != nil {
		return err
	}
	return checkSubPortLimit(id, len(trunk.SubPorts)+added)
}

// CheckTrunkManageable reports whether the trunk's subports can change.
func (s *Service) CheckTrunkManageable(projectID, id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	_, err := s.manageableTrunk(projectID, id)
	return err
}

func (s *Service) RemoveSubPorts(projectID, id string, portIDs []string, ifMatch ...*RevisionMatch) (domain.Trunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trunk, err := s.manageableTrunk(projectID, id)
	if err != nil {
		return domain.Trunk{}, err
	}
	before := cloneTrunk(trunk)
	for _, portID := range portIDs {
		index := slices.IndexFunc(trunk.SubPorts, func(subPort domain.SubPort) bool { return subPort.PortID == portID })
		if index < 0 {
			return domain.Trunk{}, trunkError("SubPortNotFound",
				"SubPort %s on trunk %s could not be found.", portID, id)
		}
		trunk.SubPorts = slices.Delete(trunk.SubPorts, index, index+1)
	}
	if err := checkRevision(ifMatch, before.StandardAttributes); err != nil {
		return domain.Trunk{}, err
	}
	s.takeTrunkDown(&trunk)
	response := cloneTrunk(trunk)
	if len(portIDs) > 0 && s.trunkHandled(trunk.PortID) {
		s.unsetSubPorts(portIDs)
		trunk.Status = domain.TrunkStatusActive
		s.revise(&trunk.StandardAttributes)
	}
	s.trunks[id] = trunk
	return response, nil
}

// forgetTrunkPort drops trunk references to a port that no longer exists.
func (s *Service) forgetTrunkPort(portID string) {
	for id, trunk := range s.trunks {
		if trunk.PortID == portID {
			delete(s.trunks, id)
			continue
		}
		trunk.SubPorts = slices.DeleteFunc(slices.Clone(trunk.SubPorts), func(subPort domain.SubPort) bool {
			return subPort.PortID == portID
		})
		s.trunks[id] = trunk
	}
}
