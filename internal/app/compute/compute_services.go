package compute

import "time"

// InternalAvailabilityZone is Nova's internal_service_availability_zone,
// which holds every service other than nova-compute.
const InternalAvailabilityZone = "internal"

// ComputeService is one Nova service record.
type ComputeService struct {
	ID        int
	UUID      string
	Binary    string
	Host      string
	Zone      string
	UpdatedAt time.Time
}

var computeServices = []ComputeService{
	{ID: HypervisorServiceID, UUID: HypervisorServiceUUID, Binary: "nova-compute", Host: ComputeHost,
		Zone: DefaultAvailabilityZone},
	{ID: 2, UUID: "1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a02", Binary: "nova-scheduler", Host: ComputeHost,
		Zone: InternalAvailabilityZone},
	{ID: 3, UUID: "1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a03", Binary: "nova-conductor", Host: ComputeHost,
		Zone: InternalAvailabilityZone},
}

// ListComputeServices returns the services in record order with the time
// of their latest state report.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L67-L86
func (s *Service) ListComputeServices() []ComputeService {
	reported := s.now().UTC().Truncate(time.Microsecond)
	services := make([]ComputeService, len(computeServices))
	for i, service := range computeServices {
		service.UpdatedAt = reported
		services[i] = service
	}
	return services
}
