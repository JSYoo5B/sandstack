package compute

import (
	"testing"

	"github.com/stretchr/testify/assert"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/domain/placement"
)

func TestClaimedResourcesReadTheFlavorAsNova(t *testing.T) {
	flavor := domain.InstanceFlavor{
		Flavor: domain.Flavor{VCPUs: 2, RAMMiB: 512, DiskGiB: 10, EphemeralGiB: 5, SwapMiB: 1025},
	}
	overridden := flavor
	overridden.ExtraSpecs = map[string]string{
		"resources:VCPU": "0", "resources1:MEMORY_MB": "100", "resources2:MEMORY_MB": "28", "hw:cpu_policy": "shared",
	}

	image := claimedResources(flavor, false)
	volume := claimedResources(flavor, true)
	replaced := claimedResources(overridden, false)

	assert.Equal(t, []placement.ClaimedResource{
		{Class: "VCPU", Amount: 2}, {Class: "MEMORY_MB", Amount: 512}, {Class: "DISK_GB", Amount: 17},
	}, image)
	assert.Equal(t, 7, volume[2].Amount)
	assert.Equal(t, []placement.ClaimedResource{
		{Class: "MEMORY_MB", Amount: 128}, {Class: "DISK_GB", Amount: 17},
	}, replaced)
}
