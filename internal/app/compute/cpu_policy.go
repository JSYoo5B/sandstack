package compute

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	cpuPolicyDedicated    = "dedicated"
	cpuPolicyShared       = "shared"
	cpuPolicyMixed        = "mixed"
	cpuThreadPolicyPrefer = "prefer"
)

var (
	cpuPolicies       = []string{cpuPolicyDedicated, cpuPolicyShared, cpuPolicyMixed}
	cpuThreadPolicies = []string{cpuThreadPolicyPrefer, "isolate", "require"}
)

type cpuPolicyChoice struct {
	policy string
	thread string
}

func (c cpuPolicyChoice) pinned() bool {
	return c.policy == cpuPolicyDedicated || c.policy == cpuPolicyMixed
}

// chooseCPUPolicies combines the CPU policies of a flavor and an image, or
// returns the refusal of values that conflict.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1776-L1865
func chooseCPUPolicies(specs map[string]string, meta *domain.ImageMeta) (cpuPolicyChoice, string) {
	var properties map[string]string
	if meta != nil {
		properties = meta.Properties
	}
	policy, imagePolicy := specs["hw:cpu_policy"], properties["hw_cpu_policy"]
	if policy != "" && !slices.Contains(cpuPolicies, policy) {
		return cpuPolicyChoice{}, "CPU policy requested from 'flavor extra specs' is invalid, given: '" + policy +
			"', available: '('dedicated', 'shared', 'mixed')'."
	}
	if (policy == cpuPolicyMixed && imagePolicy == cpuPolicyDedicated) ||
		(policy == cpuPolicyShared && (imagePolicy == cpuPolicyMixed || imagePolicy == cpuPolicyDedicated)) {
		return cpuPolicyChoice{}, "Image property 'hw_cpu_policy' is not permitted to override " +
			"CPU pinning policy set against the flavor"
	}
	if policy == "" && slices.Contains(cpuPolicies, imagePolicy) {
		policy = imagePolicy
	}

	thread, imageThread := specs["hw:cpu_thread_policy"], properties["hw_cpu_thread_policy"]
	if thread != "" && !slices.Contains(cpuThreadPolicies, thread) {
		return cpuPolicyChoice{}, "CPU thread policy requested from 'flavor extra specs' is invalid, given: '" + thread +
			"', available: '('prefer', 'isolate', 'require')'."
	}
	switch {
	case thread == "":
		thread = imageThread
	case thread != cpuThreadPolicyPrefer && imageThread != "" && imageThread != thread:
		return cpuPolicyChoice{}, "Image property 'hw_cpu_thread_policy' is not permitted to " +
			"override CPU thread pinning policy set against the flavor"
	}
	return cpuPolicyChoice{policy: policy, thread: thread}, ""
}

// checkRebuildCPUPolicies refuses an image that changes the CPU pinning, which
// is part of the NUMA topology a server keeps across a rebuild.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4051-L4091
func checkRebuildCPUPolicies(specs map[string]string, before, after *domain.ImageMeta) error {
	current, refusal := chooseCPUPolicies(specs, before)
	if refusal != "" {
		return rebuildError(ErrInvalidRebuild, "%s", refusal)
	}
	requested, refusal := chooseCPUPolicies(specs, after)
	if refusal != "" {
		return rebuildError(ErrInvalidRebuild, "%s", refusal)
	}
	if (current.pinned() || requested.pinned()) && current != requested {
		return rebuildError(ErrInvalidRebuild,
			"An instance's NUMA topology cannot be changed as part of a rebuild. "+
				"The image provided is invalid for this instance.")
	}
	return nil
}
