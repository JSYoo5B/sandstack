package compute

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// PlacementRecords is what the compute host needs of a Placement service.
type PlacementRecords interface {
	ReportHost(host placement.Host, claims []placement.Claim)
	RemoveHost(uuid string)
	HostReported(uuid string, revision uint64) bool
}

// Consumer types that Nova names when it moves allocations. The claim of a new
// server has none.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/client/report.py#L46-L48
const (
	instanceConsumer  = "COMPUTE_INSTANCE"
	migrationConsumer = "COMPUTE_MIGRATION"
)

const (
	cpuAllocationRatio   = 4.0
	statusDisabledTrait  = "COMPUTE_STATUS_DISABLED"
	placementVCPU        = "VCPU"
	placementPCPU        = "PCPU"
	placementMemory      = "MEMORY_MB"
	placementDisk        = "DISK_GB"
	mebibytesPerGibibyte = 1024
)

// hostTraits are the capabilities of the fake virt driver and the traits that
// Nova gives every compute node. COMPUTE_REMOTE_MANAGED_PORTS also depends on
// devices that the host does not have.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L109-L132
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L1279-L1319
var hostTraits = []string{
	"COMPUTE_ACCELERATORS",
	"COMPUTE_ADDRESS_SPACE_EMULATED",
	"COMPUTE_ADDRESS_SPACE_PASSTHROUGH",
	"COMPUTE_DEVICE_TAGGING",
	"COMPUTE_IMAGE_TYPE_RAW",
	"COMPUTE_MEM_BACKING_FILE",
	"COMPUTE_NET_ATTACH_INTERFACE",
	"COMPUTE_NET_ATTACH_INTERFACE_WITH_TAG",
	"COMPUTE_NODE",
	"COMPUTE_SECURITY_STATELESS_FIRMWARE",
	"COMPUTE_STORAGE_VIRTIO_FS",
	"COMPUTE_TRUSTED_CERTS",
	"COMPUTE_VOLUME_ATTACH_WITH_TAG",
	"COMPUTE_VOLUME_EXTEND",
	"COMPUTE_VOLUME_MULTI_ATTACH",
	"OWNER_NOVA",
}

// ReportPlacement tells Placement what the compute host offers and what its
// servers hold. Every request to any service calls it, so it returns before
// it reads the servers unless something may have changed.
func (s *Service) ReportPlacement(records PlacementRecords) {
	if s.computeHost.gone() {
		records.RemoveHost(HypervisorUUID)
		return
	}
	if records.HostReported(HypervisorUUID, s.revision()) {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Read the revision first: a change in between makes the next call report.
	revision := s.revision()
	traits := slices.Clone(hostTraits)
	if !s.computeHost.enabled() {
		traits = append(traits, statusDisabledTrait)
	}
	records.ReportHost(placement.Host{
		UUID: HypervisorUUID, Name: ComputeHost, Inventories: hostInventories(), Traits: traits,
		Aggregates: s.hostAggregates(), Revision: revision,
	}, s.placementClaims())
}

// revision changes whenever the servers, aggregates or compute host may have.
func (s *Service) revision() uint64 {
	return s.mu.writes() + s.computeHost.mu.writes()
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L541-L574
func hostInventories() []placement.Inventory {
	inventory := func(class string, total, reserved int, ratio float64) placement.Inventory {
		return placement.Inventory{
			ResourceClass: class, Total: total, Reserved: reserved,
			MinUnit: 1, MaxUnit: total, StepSize: 1, AllocationRatio: ratio,
		}
	}
	return []placement.Inventory{
		inventory(placementVCPU, fakeVCPUs, 0, cpuAllocationRatio),
		inventory(placementMemory, fakeMemoryMiB, reservedHostMemoryMiB, 1),
		inventory(placementDisk, fakeLocalGiB, 0, 1),
	}
}

func (s *Service) hostAggregates() []string {
	var uuids []string
	for _, aggregate := range s.aggregates.records {
		if slices.Contains(aggregate.Hosts, ComputeHost) {
			uuids = append(uuids, aggregate.UUID)
		}
	}
	return uuids
}

// hostClaim is how a server's allocation on the host differs from the one its
// flavor and its place on the host imply.
type hostClaim struct {
	state claimState
	// typed marks an allocation that Nova moved back from a migration.
	typed bool
	// flavor replaces the server's flavor.
	flavor *domain.InstanceFlavor
}

type claimState int

const (
	claimFollowsServer claimState = iota
	// claimDropped is a server whose failed rebuild deleted its allocation. Nova
	// makes another only when it schedules the server again.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4050-L4058
	claimDropped
	// claimLeft is an offloaded server whose unshelve failed before the step that
	// deletes the scheduler's allocation.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7443-L7514
	claimLeft
)

// returned records that a refused move gave the allocation back to the server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/migrate.py#L95-L125
func (c *hostClaim) returned() {
	if c.state != claimDropped {
		c.typed = true
	}
}

// revertClaim gives the server the allocation that its migration holds. Without
// one, the server keeps that of the new flavor.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5825-L5856
func (r *serverRecord) revertClaim() {
	if r.sourceClaim.state == claimDropped {
		flavor := r.server.Flavor
		r.claim.flavor = &flavor
		return
	}
	r.claim = r.sourceClaim
	r.claim.returned()
}

// strandClaim keeps what the migration of an unfinished resize holds, when
// neither a confirmation nor a revert will release it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5636-L5735
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L1812-L1868
func (s *Service) strandClaim(record *serverRecord) {
	if claim, ok := s.sourceClaim(record); ok {
		s.strandedClaims = append(s.strandedClaims, claim)
	}
}

// placementClaims lists what each server on the host holds. Until a resize is
// confirmed or reverted, its migration holds what the old flavor takes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/migrate.py#L29-L119
func (s *Service) placementClaims() []placement.Claim {
	records := slices.SortedFunc(maps.Values(s.servers), func(a, b *serverRecord) int {
		return cmp.Or(a.server.CreatedAt.Compare(b.server.CreatedAt), strings.Compare(a.server.ID, b.server.ID))
	})
	var claims []placement.Claim
	for _, record := range records {
		if source, ok := s.sourceClaim(record); ok {
			claims = append(claims, source)
		}
		holds := record.server.Placed && record.claim.state != claimDropped
		if !holds && record.claim.state != claimLeft {
			continue
		}
		claim := record.allocation(record.claim, record.server.Flavor)
		if record.claim.typed {
			claim.Type = instanceConsumer
		}
		claims = append(claims, claim)
	}
	return append(claims, s.strandedClaims...)
}

func (r *serverRecord) allocation(claim hostClaim, flavor domain.InstanceFlavor) placement.Claim {
	if claim.flavor != nil {
		flavor = *claim.flavor
	}
	return placement.Claim{
		ConsumerUUID: r.server.ID, ProjectID: r.server.ProjectID, UserID: r.server.UserID,
		Resources: claimedResources(flavor, r.server.BootVolume != nil),
	}
}

// sourceClaim is what the server's resize migration holds.
func (s *Service) sourceClaim(record *serverRecord) (placement.Claim, bool) {
	server := &record.server
	if !server.Placed || server.Resize == nil || record.sourceClaim.state == claimDropped {
		return placement.Claim{}, false
	}
	for _, migration := range slices.Backward(s.migrations) {
		if migration.ServerID == server.ID && migration.Status == domain.MigrationStatusFinished {
			claim := record.allocation(record.sourceClaim, server.Resize.Flavor)
			claim.ConsumerUUID, claim.Type = migration.UUID, migrationConsumer
			return claim, true
		}
	}
	return placement.Claim{}, false
}

var resourceSpec = regexp.MustCompile(`^resources(?:[a-zA-Z0-9_-]{1,64})?:(.+)$`)

// claimedResources reads a flavor as Nova's scheduler does. Extra specs request
// further classes and override what the flavor itself takes, also with zero.
// Nova ignores an amount that is not a nonnegative integer.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L155-L199
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/request_spec.py#L1416-L1435
func claimedResources(flavor domain.InstanceFlavor, bootsFromVolume bool) []placement.ClaimedResource {
	disk := flavor.EphemeralGiB + (flavor.SwapMiB+mebibytesPerGibibyte-1)/mebibytesPerGibibyte
	if !bootsFromVolume {
		disk += flavor.DiskGiB
	}
	requested := map[string]int{}
	for key, value := range flavor.ExtraSpecs {
		if match := resourceSpec.FindStringSubmatch(key); match != nil {
			if amount, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && amount >= 0 {
				requested[match[1]] += amount
			}
		}
	}
	own := []placement.ClaimedResource{
		{Class: placementVCPU, Amount: flavor.VCPUs},
		{Class: placementMemory, Amount: flavor.RAMMiB},
		{Class: placementDisk, Amount: disk},
	}
	if _, dedicated := requested[placementPCPU]; dedicated {
		own[0].Amount = 0
	}
	resources := make([]placement.ClaimedResource, 0, len(own)+len(requested))
	add := func(class string, amount int) {
		if amount > 0 {
			resources = append(resources, placement.ClaimedResource{Class: class, Amount: amount})
		}
	}
	for _, resource := range own {
		amount, overridden := requested[resource.Class]
		if !overridden {
			amount = resource.Amount
		}
		delete(requested, resource.Class)
		add(resource.Class, amount)
	}
	for _, class := range slices.Sorted(maps.Keys(requested)) {
		add(class, requested[class])
	}
	return resources
}
