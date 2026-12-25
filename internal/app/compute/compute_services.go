package compute

import (
	"errors"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// InternalAvailabilityZone is Nova's internal_service_availability_zone,
// which holds every service other than nova-compute.
const InternalAvailabilityZone = "internal"

const ComputeBinary = "nova-compute"

var (
	ErrServiceHostNotMapped = errors.New("compute service host not mapped")
	ErrServiceNotFound      = errors.New("compute service not found")
	ErrServiceHostsServers  = errors.New("Unable to delete compute service that is hosting instances. " +
		"Migrate or delete the instances first.")
	ErrServiceHasMigrations = errors.New("Unable to delete compute service that has in-progress migrations. " +
		"Complete the migrations or delete the instances first.")

	ErrComputeServiceUnavailable = errors.New("Compute service of " + ComputeHost + " is unavailable at this time.")
)

// ComputeService is one Nova service record.
type ComputeService struct {
	ID             int
	UUID           string
	Binary         string
	Host           string
	Zone           string
	Disabled       bool
	DisabledReason *string
	ForcedDown     bool
	UpdatedAt      time.Time
}

// Up reports whether Nova's service group considers the service alive.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/servicegroup/api.py#L72-L79
func (c ComputeService) Up() bool {
	return !c.ForcedDown
}

// ComputeServiceUpdate changes the nova-compute record. A nil field keeps
// its value, and DisabledReason applies only with Disabled.
type ComputeServiceUpdate struct {
	Disabled       *bool
	DisabledReason *string
	ForcedDown     *bool
}

type computeHostState struct {
	mu             sync.RWMutex
	disabled       bool
	disabledReason *string
	forcedDown     bool
	removed        map[int]bool
}

func (c *computeHostState) apply(update ComputeServiceUpdate) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if update.Disabled != nil {
		c.disabled = *update.Disabled
		c.disabledReason = cloneString(update.DisabledReason)
	}
	if update.ForcedDown != nil {
		c.forcedDown = *update.ForcedDown
	}
}

func (c *computeHostState) reset() {
	c.apply(ComputeServiceUpdate{Disabled: new(bool), ForcedDown: new(bool)})
	c.mu.Lock()
	defer c.mu.Unlock()

	c.removed = nil
}

func (c *computeHostState) remove(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.removed == nil {
		c.removed = map[int]bool{}
	}
	c.removed[id] = true
}

func (c *computeHostState) deleted(id int) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.removed[id]
}

// gone reports whether the nova-compute record, and with it the host's cell
// mapping and compute node, was deleted.
func (c *computeHostState) gone() bool {
	return c.deleted(HypervisorServiceID)
}

func (c *computeHostState) fill(service *ComputeService) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	service.Disabled = c.disabled
	service.DisabledReason = cloneString(c.disabledReason)
	service.ForcedDown = c.forcedDown
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/request_filter.py#L248-L260
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py#L277-L283
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/compute_filter.py#L35-L48
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py#L567-L572
func (c *computeHostState) rejection() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	switch {
	case c.disabled, c.removed[HypervisorServiceID]:
		return noValidHostMessage
	case c.forcedDown:
		return buildFailureMessage
	}
	return ""
}

// buildRejection leaves a forced host to the build, because the scheduler runs
// no filter for it. The missing allocation of a disabled host still fails it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/host_manager.py#L589-L612
func (c *computeHostState) buildRejection(forced bool) string {
	rejection := c.rejection()
	if forced && rejection == buildFailureMessage {
		return ""
	}
	return rejection
}

func (c *computeHostState) down() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.forcedDown
}

func (c *computeHostState) enabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return !c.disabled
}

var computeServices = []ComputeService{
	{ID: HypervisorServiceID, UUID: HypervisorServiceUUID, Binary: ComputeBinary, Host: ComputeHost,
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
	services := make([]ComputeService, 0, len(computeServices))
	for _, service := range computeServices {
		if !s.computeHost.deleted(service.ID) {
			services = append(services, s.reportedService(service))
		}
	}
	return services
}

func (s *Service) reportedService(service ComputeService) ComputeService {
	service.UpdatedAt = s.now().UTC().Truncate(time.Microsecond)
	if service.Binary == ComputeBinary {
		service.Zone = s.hostZone()
		s.computeHost.fill(&service)
	}
	return service
}

// FindComputeService returns the service with the host and binary.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6324-L6337
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6645-L6669
func (s *Service) FindComputeService(host, binary string) (ComputeService, error) {
	if host != ComputeHost || s.computeHost.gone() {
		return ComputeService{}, ErrServiceHostNotMapped
	}
	for _, service := range computeServices {
		if service.Binary == binary && !s.computeHost.deleted(service.ID) {
			return s.reportedService(service), nil
		}
	}
	return ComputeService{}, ErrServiceNotFound
}

// GetComputeService returns the service with the UUID.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6355-L6411
func (s *Service) GetComputeService(uuid string) (ComputeService, error) {
	for _, service := range computeServices {
		if service.UUID == uuid && !s.computeHost.deleted(service.ID) {
			return s.reportedService(service), nil
		}
	}
	return ComputeService{}, ErrServiceNotFound
}

// FindComputeServiceByID returns the service with the record number.
func (s *Service) FindComputeServiceByID(id int) (ComputeService, error) {
	for _, service := range computeServices {
		if service.ID == id && !s.computeHost.deleted(id) {
			return s.reportedService(service), nil
		}
	}
	return ComputeService{}, ErrServiceNotFound
}

// DeleteComputeService removes the service record until the sandbox resets.
// Deleting nova-compute also unmaps its host and takes it out of every
// aggregate, and is refused while the host has servers or a migration that no
// one has confirmed, reverted or failed.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L242-L366
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3300-L3342
func (s *Service) DeleteComputeService(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == HypervisorServiceID {
		if s.placedServers() > 0 {
			return ErrServiceHostsServers
		}
		if s.unfinishedMigration() {
			return ErrServiceHasMigrations
		}
		s.aggregates.removeHost()
	}
	s.computeHost.remove(id)
	return nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6277-L6294
func (s *Service) HostStatus(server domain.Server) string {
	switch {
	case !server.Placed || s.computeHost.gone():
		return ""
	case s.computeHost.down():
		return "DOWN"
	case !s.computeHost.enabled():
		return "MAINTENANCE"
	}
	return "UP"
}

// UpdateComputeHostService changes the nova-compute record and returns it.
func (s *Service) UpdateComputeHostService(update ComputeServiceUpdate) ComputeService {
	s.computeHost.apply(update)
	return s.reportedService(computeServices[0])
}
