package compute

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func flavorWithSpecs(specs map[string]string) domain.InstanceFlavor {
	return domain.InstanceFlavor{Flavor: domain.Flavor{VCPUs: 1, RAMMiB: 512}, ExtraSpecs: specs}
}

func imageWithProperties(properties map[string]string) *domain.ImageMeta {
	return &domain.ImageMeta{Properties: properties}
}

func TestGuestConstraintsCombineCPUPolicies(t *testing.T) {
	for _, test := range []struct {
		name          string
		flavor, image map[string]string
		want          cpuPolicyChoice
	}{
		{"image alone", nil, map[string]string{"hw_cpu_policy": "dedicated"}, cpuPolicyChoice{policy: "dedicated"}},
		{
			"flavor over image", map[string]string{"hw:cpu_policy": "dedicated"},
			map[string]string{"hw_cpu_policy": "shared"}, cpuPolicyChoice{policy: "dedicated"},
		},
		{
			"preferring flavor", map[string]string{"hw:cpu_policy": "dedicated", "hw:cpu_thread_policy": "prefer"},
			map[string]string{"hw_cpu_thread_policy": "isolate"},
			cpuPolicyChoice{policy: "dedicated", thread: "prefer"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			topology, err := newGuestConstraints(
				flavorWithSpecs(test.flavor), imageWithProperties(test.image)).numaConstraints()

			require.NoError(t, err)
			require.NotNil(t, topology)
			assert.Equal(t, test.want, topology.policies)
		})
	}
}

func TestCheckRebuildTopology(t *testing.T) {
	const refusal = "An instance's NUMA topology cannot be changed as part of a rebuild. " +
		"The image provided is invalid for this instance."
	plain := imageWithProperties(nil)
	shared := imageWithProperties(map[string]string{"hw_cpu_policy": "shared"})
	dedicated := imageWithProperties(map[string]string{"hw_cpu_policy": "dedicated"})
	isolated := imageWithProperties(map[string]string{
		"hw_cpu_policy": "dedicated", "hw_cpu_thread_policy": "isolate",
	})
	unset := flavorWithSpecs(nil)

	assert.EqualError(t, checkRebuildTopology(unset, dedicated, plain), refusal)
	assert.EqualError(t, checkRebuildTopology(unset, dedicated, isolated), refusal)
	assert.NoError(t, checkRebuildTopology(unset, nil, shared))
	assert.NoError(t, checkRebuildTopology(unset, dedicated, dedicated))
	assert.NoError(t, checkRebuildTopology(
		flavorWithSpecs(map[string]string{"hw:cpu_policy": "dedicated"}), plain, dedicated))
}
