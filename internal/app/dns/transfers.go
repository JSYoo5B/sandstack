package dns

import (
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// TransferSortKeys are the sort keys of both transfer lists.
var TransferSortKeys = []string{"created_at", "id", "updated_at"}

// CreateTransferRequest offers a zone to another project, or to any project
// that knows the key.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) CreateTransferRequest(caller Caller, zoneID string, body any) (domain.TransferRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.readableZone(caller, zoneID)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	object, err := requireObject(body)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	// The controller overwrites these two before it reads the body.
	object.take("zone_id")
	object.take("zone_name")
	request := &domain.TransferRequest{ZoneID: zone.ID, ZoneName: zone.Name}
	if err := parseTransferRequest(object, request); err != nil {
		return domain.TransferRequest{}, err
	}
	if zone.Deleting() {
		return domain.TransferRequest{}, badRequest("Can not transfer a deleting zone")
	}
	if err := s.check(caller, "create_zone_transfer_request", ownedBy(zone.ProjectID)); err != nil {
		return domain.TransferRequest{}, err
	}
	if err := requireProject(caller); err != nil {
		return domain.TransferRequest{}, err
	}
	for _, other := range s.requests {
		if other.ZoneID == zone.ID && other.Status == domain.StatusActive && seesRequest(caller, *other) {
			return domain.TransferRequest{}, &Error{Kind: KindDuplicateTransferRequest}
		}
	}
	request.ID = s.newID()
	request.ProjectID = caller.projectID()
	request.Key = s.newTransferKey()
	request.Status = domain.StatusActive
	request.CreatedAt = s.timestamp()
	s.requests[request.ID] = request
	return *request, nil
}

func parseTransferRequest(body *Object, request *domain.TransferRequest) error {
	current := func(value any) any {
		if request.ID == "" {
			return nil
		}
		return value
	}
	return parseMembers(body, map[string]member{
		"id":         {current: current(request.ID)},
		"zone_id":    {immutable: true, current: request.ZoneID},
		"project_id": {current: current(request.ProjectID)},
		"target_project_id": {
			immutable: true, current: request.TargetProjectID,
			set: func(value any) (err error) {
				request.TargetProjectID, err = readText("target_tenant_id", value, 0)
				return err
			},
		},
		"description": {writable: true, set: func(value any) (err error) {
			request.Description, err = readText("description", value, maxDescription)
			return err
		}},
		"key":        {current: current(request.Key)},
		"status":     {current: current(string(request.Status))},
		"zone_name":  {immutable: true, current: request.ZoneName},
		"created_at": {current: stamp(request.CreatedAt)},
		"updated_at": {current: stamp(request.UpdatedAt)},
	}, "transfer_request")
}

// GetTransferRequest shows a request to its owner and to projects that may
// accept it.
func (s *Service) GetTransferRequest(caller Caller, requestID string) (domain.TransferRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	request, err := s.readableRequest(caller, requestID)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	return *request, nil
}

func (s *Service) readableRequest(caller Caller, requestID string) (*domain.TransferRequest, error) {
	request, ok := s.requests[canonicalID(requestID)]
	if !ok {
		return nil, errTransferRequestNotFound
	}
	target := ownedBy(request.ProjectID)
	target["target_project_id"] = optionalText(request.TargetProjectID)
	if err := s.check(caller, "get_zone_transfer_request", target); err != nil {
		return nil, err
	}
	return request, nil
}

// SeesTransferDetail reports whether the caller may read the key and the
// projects of a request.
func (s *Service) SeesTransferDetail(caller Caller, request domain.TransferRequest) bool {
	return s.check(caller, "get_zone_transfer_request_detailed", ownedBy(request.ProjectID)) == nil
}

func seesRequest(caller Caller, request domain.TransferRequest) bool {
	return caller.sees(request.ProjectID) ||
		request.TargetProjectID != nil && *request.TargetProjectID == caller.projectID()
}

func (s *Service) ListTransferRequests(caller Caller, query ListQuery) (Page[domain.TransferRequest], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_zone_transfer_requests", nil); err != nil {
		return Page[domain.TransferRequest]{}, err
	}
	var visible []*domain.TransferRequest
	if caller.projectID() != "" || caller.AllProjects {
		for _, request := range s.requests {
			if seesRequest(caller, *request) && matchesAll(request, query.Filters, requestColumn) {
				visible = append(visible, request)
			}
		}
	}
	return copyPage(s.requests, visible, len(visible), query, requestColumn)
}

func (s *Service) UpdateTransferRequest(
	caller Caller, requestID string, body any,
) (domain.TransferRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.readableRequest(caller, requestID)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	object, err := requireObject(body)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	request := *stored
	if err := parseTransferRequest(object, &request); err != nil {
		return domain.TransferRequest{}, err
	}
	if err := s.check(caller, "update_zone_transfer_request", ownedBy(request.ProjectID)); err != nil {
		return domain.TransferRequest{}, err
	}
	if !caller.sees(request.ProjectID) {
		return domain.TransferRequest{}, errTransferRequestNotFound
	}
	now := s.timestamp()
	request.UpdatedAt = &now
	*stored = request
	return request, nil
}

func (s *Service) DeleteTransferRequest(caller Caller, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	request, ok := s.requests[canonicalID(requestID)]
	if !ok || !seesRequest(caller, *request) {
		return errTransferRequestNotFound
	}
	if err := s.check(caller, "delete_zone_transfer_request", ownedBy(request.ProjectID)); err != nil {
		return err
	}
	if !caller.sees(request.ProjectID) {
		return errTransferRequestNotFound
	}
	delete(s.requests, request.ID)
	return nil
}

// AcceptTransfer moves the zone and its record sets to the caller's project.
// A refusal leaves no accept behind.
func (s *Service) AcceptTransfer(caller Caller, body any) (domain.TransferAccept, error) {
	object, err := requireObject(body)
	if err != nil {
		return domain.TransferAccept{}, err
	}
	accept := &domain.TransferAccept{}
	if err := parseTransferAccept(object, accept); err != nil {
		return domain.TransferAccept{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	request, err := s.readableRequest(caller, accept.RequestID)
	if err != nil {
		return domain.TransferAccept{}, err
	}
	if request.Status != domain.StatusActive {
		return domain.TransferAccept{}, &Error{
			Kind: KindInvalidTransfer, Message: "Zone Transfer Request has been used",
		}
	}
	if request.Key != accept.Key {
		return domain.TransferAccept{}, &Error{
			Kind: KindInvalidKey, Message: "Key does not match stored key for request",
		}
	}
	target := policy.Target{"target_project_id": optionalText(request.TargetProjectID)}
	if err := s.check(caller, "create_zone_transfer_accept", target); err != nil {
		return domain.TransferAccept{}, err
	}
	if err := requireProject(caller); err != nil {
		return domain.TransferAccept{}, err
	}
	zone, ok := s.zones[request.ZoneID]
	if !ok {
		return domain.TransferAccept{}, ErrZoneNotFound
	}
	if zone.Deleting() {
		return domain.TransferAccept{}, badRequest("Can not transfer a deleting zone")
	}
	if err := s.checkZoneQuota(caller.projectID()); err != nil {
		return domain.TransferAccept{}, err
	}

	now := s.timestamp()
	zone.ProjectID = caller.projectID()
	zone.Touch(now)
	for _, set := range s.zoneRecordSets(zone.ID) {
		set.ProjectID = zone.ProjectID
	}
	request.Status, request.UpdatedAt = domain.StatusComplete, &now
	accept.ID, accept.ZoneID, accept.ProjectID = s.newID(), zone.ID, zone.ProjectID
	accept.Status, accept.CreatedAt, accept.UpdatedAt = domain.StatusComplete, now, &now
	s.accepts[accept.ID] = accept
	return *accept, nil
}

func parseTransferAccept(body *Object, accept *domain.TransferAccept) error {
	hasKey := false
	err := parseMembers(body, map[string]member{
		"id": {},
		"zone_transfer_request_id": {immutable: true, set: func(value any) (err error) {
			accept.RequestID, err = readID(value)
			return err
		}},
		"project_id": {},
		"key": {writable: true, set: func(value any) error {
			key, err := readText("key", value, 160)
			if err != nil {
				return err
			}
			if key == nil {
				return valueError("Field `key' cannot be None")
			}
			accept.Key, hasKey = *key, true
			return nil
		}},
		"status":     {},
		"zone_id":    {},
		"created_at": {},
		"updated_at": {},
	}, "transfer_accept")
	if err == nil && !hasKey {
		return invalidObject(missing("key", []string{"key"}, "records", 0))
	}
	return err
}

func (s *Service) GetTransferAccept(caller Caller, acceptID string) (domain.TransferAccept, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	accept, ok := s.accepts[canonicalID(acceptID)]
	if !ok || !caller.sees(accept.ProjectID) {
		return domain.TransferAccept{}, errTransferAcceptNotFound
	}
	if err := s.check(caller, "get_zone_transfer_accept", ownedBy(accept.ProjectID)); err != nil {
		return domain.TransferAccept{}, err
	}
	return *accept, nil
}

// ListTransferAccepts counts every project's accepts even when it lists only
// the caller's, as Designate does.
func (s *Service) ListTransferAccepts(caller Caller, query ListQuery) (Page[domain.TransferAccept], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_zone_transfer_accepts", nil); err != nil {
		return Page[domain.TransferAccept]{}, err
	}
	var visible []*domain.TransferAccept
	matching := 0
	for _, accept := range s.accepts {
		if !matchesAll(accept, query.Filters, acceptColumn) {
			continue
		}
		matching++
		if caller.sees(accept.ProjectID) {
			visible = append(visible, accept)
		}
	}
	return copyPage(s.accepts, visible, matching, query, acceptColumn)
}

// copyPage cuts one page and copies it out of the storage.
func copyPage[T any](
	stored map[string]*T, visible []*T, total int, query ListQuery, read column[*T],
) (Page[T], error) {
	page := Page[T]{Total: total}
	items, err := paginate(stored, visible, query, read)
	for _, item := range items {
		page.Items = append(page.Items, *item)
	}
	return page, err
}

func requestColumn(request *domain.TransferRequest, name string) any {
	switch name {
	case "id":
		return request.ID
	case "created_at":
		return request.CreatedAt
	case "updated_at":
		return optionalTime(request.UpdatedAt)
	case "status":
		return string(request.Status)
	default:
		return nil
	}
}

func acceptColumn(accept *domain.TransferAccept, name string) any {
	switch name {
	case "id":
		return accept.ID
	case "created_at":
		return accept.CreatedAt
	case "updated_at":
		return optionalTime(accept.UpdatedAt)
	case "status":
		return string(accept.Status)
	default:
		return nil
	}
}
