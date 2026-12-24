package compute

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/stretchr/testify/assert"
)

func imageWithProperties(properties map[string]string) *domain.ImageMeta {
	return &domain.ImageMeta{Properties: properties}
}

func TestChooseCPUPolicies(t *testing.T) {
	const pinningRefusal = "Image property 'hw_cpu_policy' is not permitted to override " +
		"CPU pinning policy set against the flavor"
	const threadRefusal = "Image property 'hw_cpu_thread_policy' is not permitted to override " +
		"CPU thread pinning policy set against the flavor"
	for _, test := range []struct {
		name, flavor, image, flavorThread, imageThread string

		want    cpuPolicyChoice
		refusal string
	}{
		{name: "none"},
		{name: "image alone", image: "dedicated", want: cpuPolicyChoice{policy: "dedicated"}},
		{name: "flavor wins", flavor: "dedicated", image: "shared", want: cpuPolicyChoice{policy: "dedicated"}},
		{name: "shared flavor", flavor: "shared", image: "dedicated", refusal: pinningRefusal},
		{name: "shared flavor, mixed image", flavor: "shared", image: "mixed", refusal: pinningRefusal},
		{name: "mixed flavor", flavor: "mixed", image: "dedicated", refusal: pinningRefusal},
		{
			name: "unknown flavor policy", flavor: "bogus",
			refusal: "CPU policy requested from 'flavor extra specs' is invalid, given: 'bogus', " +
				"available: '('dedicated', 'shared', 'mixed')'.",
		},
		{
			name: "preferring flavor", flavor: "dedicated", flavorThread: "prefer", imageThread: "isolate",
			want: cpuPolicyChoice{policy: "dedicated", thread: "prefer"},
		},
		{name: "isolating flavor", flavorThread: "isolate", imageThread: "require", refusal: threadRefusal},
	} {
		t.Run(test.name, func(t *testing.T) {
			specs := map[string]string{}
			if test.flavor != "" {
				specs["hw:cpu_policy"] = test.flavor
			}
			if test.flavorThread != "" {
				specs["hw:cpu_thread_policy"] = test.flavorThread
			}

			choice, refusal := chooseCPUPolicies(specs, imageWithProperties(map[string]string{
				"hw_cpu_policy": test.image, "hw_cpu_thread_policy": test.imageThread,
			}))

			assert.Equal(t, test.refusal, refusal)
			assert.Equal(t, test.want, choice)
		})
	}
}

func TestCheckRebuildCPUPoliciesKeepsPinning(t *testing.T) {
	const refusal = "An instance's NUMA topology cannot be changed as part of a rebuild. " +
		"The image provided is invalid for this instance."
	plain := imageWithProperties(nil)
	shared := imageWithProperties(map[string]string{"hw_cpu_policy": "shared"})
	dedicated := imageWithProperties(map[string]string{"hw_cpu_policy": "dedicated"})
	isolated := imageWithProperties(map[string]string{
		"hw_cpu_policy": "dedicated", "hw_cpu_thread_policy": "isolate",
	})

	assert.EqualError(t, checkRebuildCPUPolicies(nil, plain, dedicated), refusal)
	assert.EqualError(t, checkRebuildCPUPolicies(nil, dedicated, plain), refusal)
	assert.EqualError(t, checkRebuildCPUPolicies(nil, dedicated, isolated), refusal)
	assert.NoError(t, checkRebuildCPUPolicies(nil, nil, shared))
	assert.NoError(t, checkRebuildCPUPolicies(nil, dedicated, dedicated))
	assert.NoError(t, checkRebuildCPUPolicies(map[string]string{"hw:cpu_policy": "dedicated"}, plain, dedicated))
}
