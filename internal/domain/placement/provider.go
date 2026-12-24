// Package placement holds the resources of the Placement service.
package placement

import (
	"math"
	"math/big"
	"time"
)

// CustomPrefix starts the name of every resource class and trait that a user
// can create.
const CustomPrefix = "CUSTOM_"

// MaxInt is the largest value of an inventory's integer columns.
const MaxInt = math.MaxInt32

// StandardResourceClasses are the classes of os-resource-classes in the order
// of their database IDs.
//
// https://github.com/openstack/os-resource-classes/blob/70df84771a5df5c85fd266286a9d5660c41bb94f/os_resource_classes/__init__.py
var StandardResourceClasses = []string{
	"VCPU", "MEMORY_MB", "DISK_GB", "PCI_DEVICE", "SRIOV_NET_VF",
	"NUMA_SOCKET", "NUMA_CORE", "NUMA_THREAD", "NUMA_MEMORY_MB",
	"IPV4_ADDRESS", "VGPU", "VGPU_DISPLAY_HEAD",
	"NET_BW_EGR_KILOBIT_PER_SEC", "NET_BW_IGR_KILOBIT_PER_SEC",
	"PCPU", "MEM_ENCRYPTION_CONTEXT", "FPGA", "PGPU",
	"NET_PACKET_RATE_KILOPACKET_PER_SEC",
	"NET_PACKET_RATE_EGR_KILOPACKET_PER_SEC",
	"NET_PACKET_RATE_IGR_KILOPACKET_PER_SEC",
}

// ResourceProvider is one node of a provider tree. A root provider has no
// ParentUUID and is its own root.
type ResourceProvider struct {
	UUID       string
	Name       string
	Generation int
	ParentUUID string
	RootUUID   string
	CreatedAt  time.Time
	// UpdatedAt is zero until the record changes.
	UpdatedAt time.Time
}

// ModifiedAt is the time of the last change to the provider.
func (p ResourceProvider) ModifiedAt() time.Time {
	return modifiedAt(p.CreatedAt, p.UpdatedAt)
}

// Inventory is the quantity of one resource class that a provider offers.
type Inventory struct {
	ResourceClass   string
	Total           int
	Reserved        int
	MinUnit         int
	MaxUnit         int
	StepSize        int
	AllocationRatio float64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (i Inventory) ModifiedAt() time.Time {
	return modifiedAt(i.CreatedAt, i.UpdatedAt)
}

// Capacity is the allocatable amount, rounded toward zero.
func (i Inventory) Capacity() *big.Int {
	limit := i.limit()
	if math.IsInf(limit, 0) {
		return big.NewInt(int64(math.Copysign(1, limit)))
	}
	capacity, _ := big.NewFloat(limit).Int(nil)
	return capacity
}

func (i Inventory) limit() float64 {
	return float64(i.Total-i.Reserved) * i.AllocationRatio
}

// Fits reports whether the amount is within the capacity that others leave.
func (i Inventory) Fits(used, amount int) bool {
	return float64(used)+float64(amount) <= i.limit()
}

// Permits reports whether one allocation may have the amount.
func (i Inventory) Permits(amount int) bool {
	return amount >= i.MinUnit && amount <= i.MaxUnit && amount%i.StepSize == 0
}

func modifiedAt(created, updated time.Time) time.Time {
	if updated.IsZero() {
		return created
	}
	return updated
}
