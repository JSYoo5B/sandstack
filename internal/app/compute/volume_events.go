package compute

// VolumeEvents delivers Block Storage's volume events to servers.
type VolumeEvents struct {
	compute      *Service
	sender       ActionRequest
	newRequestID func() string
}

func NewVolumeEvents(compute *Service, sender ActionRequest, newRequestID func() string) *VolumeEvents {
	return &VolumeEvents{compute: compute, sender: sender, newRequestID: newRequestID}
}

func (e *VolumeEvents) VolumeExtended(volumeID string, serverIDs []string) {
	request := e.sender
	request.RequestID = e.newRequestID()
	events := make([]ExternalEvent, len(serverIDs))
	for i, serverID := range serverIDs {
		events[i] = ExternalEvent{ServerID: serverID, Name: EventVolumeExtended, Tag: &volumeID}
	}
	e.compute.DeliverExternalEvents(request, events)
}
