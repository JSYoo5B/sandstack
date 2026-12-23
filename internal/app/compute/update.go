package compute

import (
	"cmp"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// ServerUpdate lists the server fields a PUT request changes. A nil Name
// keeps the name; SetDescription replaces the description with Description.
type ServerUpdate struct {
	Name           *string
	AutoDiskConfig *bool
	SetDescription bool
	Description    *string
	Hostname       *string
	AccessIPv4     *string
	AccessIPv6     *string
	SetPinnedZone  bool
	PinnedZone     *string
}

// PinnedZoneError carries Nova's message for a refused zone pin.
type PinnedZoneError struct {
	Reason string
}

func (e *PinnedZoneError) Error() string { return e.Reason }

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1000-L1034
func pinZone(server *domain.Server, currentZone string, requested *string) error {
	switch {
	case requested == nil:
		server.RequestedZone = ""
	case server.RequestedZone != "":
		if *requested != server.RequestedZone {
			return &PinnedZoneError{Reason: "Cannot change pinned availability zone directly. " +
				"Unpin first by setting pinned_availability_zone to null."}
		}
	case *requested != currentZone:
		return &PinnedZoneError{Reason: fmt.Sprintf(
			"Server can only be pinned to its current availability zone '%s', but '%s' was requested.",
			cmp.Or(currentZone, "None"), *requested)}
	default:
		server.RequestedZone = *requested
	}
	return nil
}

// UpdateName changes only the server name and returns its current live detail.
func (s *Service) UpdateName(projectID, serverID string, name *string) (ServerDetail, error) {
	return s.Update(projectID, serverID, ServerUpdate{Name: name})
}

// Update changes the requested fields and returns the current live detail.
func (s *Service) Update(projectID, serverID string, update ServerUpdate) (ServerDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return ServerDetail{}, ErrServerNotFound
	}
	if update.SetPinnedZone {
		current := s.liveDetail(record).AvailabilityZone
		if err := pinZone(&record.server, current, update.PinnedZone); err != nil {
			return ServerDetail{}, err
		}
	}
	changed := false
	if update.Name != nil && record.server.Name != *update.Name {
		record.server.Name = *update.Name
		changed = true
	}
	if update.AutoDiskConfig != nil && record.server.AutoDiskConfig != *update.AutoDiskConfig {
		record.server.AutoDiskConfig = *update.AutoDiskConfig
		changed = true
	}
	if update.SetDescription && !sameString(record.server.Description, update.Description) {
		record.server.Description = cloneString(update.Description)
		changed = true
	}
	if update.Hostname != nil && record.server.Hostname != *update.Hostname {
		record.server.Hostname = *update.Hostname
		changed = true
	}
	for _, field := range []struct{ current, requested *string }{
		{&record.server.AccessIPv4, update.AccessIPv4},
		{&record.server.AccessIPv6, update.AccessIPv6},
	} {
		if field.requested != nil && *field.current != *field.requested {
			*field.current = *field.requested
			changed = true
		}
	}
	if changed {
		record.server.UpdatedAt = s.now().UTC()
	}
	return s.liveDetail(record), nil
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
