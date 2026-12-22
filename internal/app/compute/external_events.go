package compute

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	EventVolumeExtended          = "volume-extended"
	EventPowerUpdate             = "power-update"
	EventAcceleratorRequestBound = "accelerator-request-bound"

	PowerUpdateOn  = "POWER_ON"
	PowerUpdateOff = "POWER_OFF"
)

// ExternalEvent is one event another service reports for a server.
type ExternalEvent struct {
	ServerID string
	Name     string
	Tag      *string
}

// ExternalEventOutcome is how Compute handled one external event.
type ExternalEventOutcome int

const (
	ExternalEventAccepted ExternalEventOutcome = iota
	ExternalEventServerNotFound
	ExternalEventTagMissing
	ExternalEventServerUnplaced
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L29-L30
var tagRequiredEvents = []string{EventVolumeExtended, EventPowerUpdate, EventAcceleratorRequestBound}

// DeliverExternalEvents classifies each event and records the instance
// actions Nova starts for accepted events.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L98-L179
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6207-L6231
func (s *Service) DeliverExternalEvents(request ActionRequest, events []ExternalEvent) []ExternalEventOutcome {
	s.mu.Lock()
	defer s.mu.Unlock()

	outcomes := make([]ExternalEventOutcome, len(events))
	var accepted []int
	for i, event := range events {
		record, ok := s.servers[event.ServerID]
		switch {
		case !ok || (!request.Admin && record.server.ProjectID != request.ProjectID):
			outcomes[i] = ExternalEventServerNotFound
		case event.Tag == nil && slices.Contains(tagRequiredEvents, event.Name):
			outcomes[i] = ExternalEventTagMissing
		case !record.server.Placed:
			outcomes[i] = ExternalEventServerUnplaced
		default:
			outcomes[i] = ExternalEventAccepted
			accepted = append(accepted, i)
		}
	}
	for _, i := range accepted {
		if action := externalEventAction(events[i]); action != "" {
			record := s.servers[events[i].ServerID]
			s.recordAction(record, request, action)
			if events[i].Name == EventPowerUpdate {
				setEvents(record, "", eventPowerUpdate)
			}
		}
	}
	return outcomes
}

func externalEventAction(event ExternalEvent) string {
	switch {
	case event.Name == EventVolumeExtended:
		return domain.ActionExtendVolume
	case event.Name != EventPowerUpdate:
		return ""
	case *event.Tag == PowerUpdateOn:
		return domain.ActionStart
	case *event.Tag == PowerUpdateOff:
		return domain.ActionStop
	}
	return ""
}
