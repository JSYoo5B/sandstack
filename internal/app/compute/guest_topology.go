package compute

import (
	"math/big"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// guestTopology is the NUMA topology Nova derives from a flavor and an image.
// The emulator threads policy comes from the flavor alone, so it is left out.
type guestTopology struct {
	cells    []guestCell
	pages    memoryPages
	policies cpuPolicyChoice
}

type guestCell struct {
	shared, dedicated cpuSet
	memory            int
}

// memoryPages is a page size request. The size is a keyword or a number of
// KiB, so that different spellings of one size are equal.
type memoryPages struct {
	size      string
	requested bool
}

func newGuestCell(cpus, dedicated cpuSet, memory int) guestCell {
	shared := cpus.minus(dedicated)
	return guestCell{shared: shared, dedicated: cpus.minus(shared), memory: memory}
}

func (c guestCell) equal(other guestCell) bool {
	return slices.Equal(c.shared, other.shared) && slices.Equal(c.dedicated, other.dedicated) &&
		c.memory == other.memory
}

func (t *guestTopology) equal(other *guestTopology) bool {
	if t == nil || other == nil {
		return t == other
	}
	return t.pages == other.pages && t.policies == other.policies &&
		slices.EqualFunc(t.cells, other.cells, guestCell.equal)
}

// checkRebuildTopology refuses an image that changes the NUMA topology, which
// a server keeps across a rebuild.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4051-L4091
func checkRebuildTopology(flavor domain.InstanceFlavor, before, after *domain.ImageMeta) error {
	current, err := newGuestConstraints(flavor, before).numaConstraints()
	if err != nil {
		return err
	}
	requested, err := newGuestConstraints(flavor, after).numaConstraints()
	if err != nil {
		return err
	}
	if !current.equal(requested) {
		return refuseConstraint("An instance's NUMA topology cannot be changed as part of a rebuild. " +
			"The image provided is invalid for this instance.")
	}
	return nil
}

// pinnedCPUs returns the guest CPUs that a policy dedicates to the guest.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2524-L2547
func (c guestConstraints) pinnedCPUs(policy string) (cpuSet, error) {
	switch policy {
	case cpuPolicyDedicated:
		return flavorCPUs(c.flavor.VCPUs), nil
	case cpuPolicyMixed:
		if dedicated, err := c.dedicatedCPUs(); dedicated != nil || err != nil {
			return dedicated, err
		}
		return c.realtimeCPUs()
	}
	return nil, nil
}

// spreadCells divides the flavor evenly over the nodes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1868-L1898
func (c guestConstraints) spreadCells(nodes int, dedicated cpuSet) []guestCell {
	cells := make([]guestCell, nodes)
	cpus := c.flavor.VCPUs / nodes
	for node := range cells {
		first := node * cpus
		cells[node] = newGuestCell(
			newCPUSet(cpuRange{first, first + cpus - 1}), dedicated, c.flavor.RAMMiB/nodes)
	}
	return cells
}

func parsePageSize(value string) (memoryPages, error) {
	if value == "any" || value == "large" || value == "small" {
		return memoryPages{size: value, requested: true}, nil
	}
	if digits, ok := integers.NormalizeDecimalDigits(value); ok && digits != "" {
		digits = strings.TrimLeft(digits, "0")
		return memoryPages{size: digits, requested: digits != ""}, nil
	}
	match := byteSize.FindStringSubmatch(value)
	if match == nil {
		return memoryPages{}, refuseConstraint("Invalid memory page size '%s'", value)
	}
	return memoryPages{
		size:      strings.TrimLeft(kibibytes(match[1], match[2], match[3]), "0"),
		requested: strings.Trim(match[1], "+-.0") != "",
	}, nil
}

// kibibytes rounds a size up to bytes and then down to KiB, as Nova stores it.
//
// https://github.com/openstack/oslo.utils/blob/2c0aee65e966303b6f9f350687bf70a0d2f8f77b/oslo_utils/strutils.py#L259-L370
func kibibytes(magnitude, prefix, unit string) string {
	bytes, ok := new(big.Rat).SetString(magnitude)
	if !ok {
		return ""
	}
	if prefix != "" {
		power := strings.Index("KMGTPEZYRQ", prefix[:1]) + 1
		bytes.Mul(bytes, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(10*power))))
	}
	if unit != "B" {
		bytes.Quo(bytes, big.NewRat(8, 1))
	}
	whole, rest := new(big.Int).QuoRem(bytes.Num(), bytes.Denom(), new(big.Int))
	if rest.Sign() > 0 {
		whole.Add(whole, big.NewInt(1))
	}
	return whole.Quo(whole, big.NewInt(1024)).String()
}
