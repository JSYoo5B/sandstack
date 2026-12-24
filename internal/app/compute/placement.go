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
// servers hold. Calling it again without a change has no effect.
func (s *Service) ReportPlacement(records PlacementRecords) {
	if s.computeHost.gone() {
		records.RemoveHost(HypervisorUUID)
		return
	}
	traits := slices.Clone(hostTraits)
	if !s.computeHost.enabled() {
		traits = append(traits, statusDisabledTrait)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	records.ReportHost(placement.Host{
		UUID: HypervisorUUID, Name: ComputeHost, Inventories: hostInventories(), Traits: traits,
		Aggregates: s.hostAggregates(),
	}, s.placementClaims())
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
		server := record.server
		if !server.Placed {
			continue
		}
		claim := placement.Claim{ConsumerUUID: server.ID, ProjectID: server.ProjectID, UserID: server.UserID}
		if moved, ok := s.migrationClaim(server); ok {
			claims = append(claims, moved)
		}
		if record.claimRestored {
			claim.Type = instanceConsumer
		}
		claim.Resources = claimedResources(server.Flavor, server.BootVolume != nil)
		claims = append(claims, claim)
	}
	return append(claims, s.strandedClaims...)
}

func (s *Service) migrationClaim(server domain.Server) (placement.Claim, bool) {
	if server.Resize == nil {
		return placement.Claim{}, false
	}
	for _, migration := range slices.Backward(s.migrations) {
		if migration.ServerID == server.ID {
			return placement.Claim{
				ConsumerUUID: migration.UUID, ProjectID: server.ProjectID, UserID: server.UserID,
				Type: migrationConsumer, Resources: claimedResources(server.Resize.Flavor, server.BootVolume != nil),
			}, migration.Status == domain.MigrationStatusFinished
		}
	}
	return placement.Claim{}, false
}

// strandClaim keeps what the migration of an unfinished resize holds, when
// neither a confirmation nor a revert will release it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5630-L5682
func (s *Service) strandClaim(server domain.Server) {
	if claim, ok := s.migrationClaim(server); ok {
		s.strandedClaims = append(s.strandedClaims, claim)
	}
}

var resourceSpec = regexp.MustCompile(`^resources(?:[a-zA-Z0-9_-]{1,64})?:(.+)$`)

// claimedResources reads a flavor as Nova's scheduler does. Extra specs
// override the amounts of the classes that the host offers.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L155-L199
func claimedResources(flavor domain.InstanceFlavor, bootsFromVolume bool) []placement.ClaimedResource {
	disk := flavor.EphemeralGiB + (flavor.SwapMiB+mebibytesPerGibibyte-1)/mebibytesPerGibibyte
	if !bootsFromVolume {
		disk += flavor.DiskGiB
	}
	overrides := map[string]int{}
	for key, value := range flavor.ExtraSpecs {
		if match := resourceSpec.FindStringSubmatch(key); match != nil {
			if amount, err := strconv.Atoi(value); err == nil {
				overrides[match[1]] += amount
			}
		}
	}
	var resources []placement.ClaimedResource
	for _, resource := range []placement.ClaimedResource{
		{Class: placementVCPU, Amount: flavor.VCPUs},
		{Class: placementMemory, Amount: flavor.RAMMiB},
		{Class: placementDisk, Amount: disk},
	} {
		if amount, ok := overrides[resource.Class]; ok {
			resource.Amount = amount
		}
		if resource.Amount > 0 {
			resources = append(resources, resource)
		}
	}
	return resources
}
