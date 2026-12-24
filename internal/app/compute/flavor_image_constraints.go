package compute

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	ErrFlavorImageConstraint = errors.New("flavor and image properties are inconsistent")
	ErrExtraSpecNumber       = errors.New("extra spec is not a number")
	ErrPCINUMAAffinity       = errors.New("invalid PCI NUMA affinity policy")
	ErrImageNameMissing      = errors.New("image metadata has no name")
	ErrPCINUMAAffinityImage  = errors.New("image overrides the PCI NUMA affinity policy")
)

const (
	cpuPolicyDedicated = "dedicated"
	cpuPolicyShared    = "shared"
	cpuPolicyMixed     = "mixed"

	emulatorThreadsIsolate = "isolate"

	numaNodesMax = 128
)

var (
	cpuPolicies         = []string{cpuPolicyDedicated, cpuPolicyShared, cpuPolicyMixed}
	cpuThreadPolicies   = []string{"prefer", "isolate", "require"}
	emulatorPolicies    = []string{"share", emulatorThreadsIsolate}
	pciAffinityPolicies = []string{"required", "legacy", "preferred", "socket"}
	soundModels         = []string{"sb16", "es1370", "pcspk", "ac97", "ich6", "ich9", "usb", "virtio"}

	vcpuResource        = regexp.MustCompile(`^resources([1-9][0-9]*)?:VCPU`)
	pcpuResource        = regexp.MustCompile(`^resources([1-9][0-9]*)?:PCPU`)
	hyperthreadingTrait = regexp.MustCompile(`^trait([1-9][0-9]*)?:HW_CPU_HYPERTHREADING`)
	byteSize            = regexp.MustCompile(`^([-+]?\d*\.?\d+)([KMGTPEZYRQ]i?)?(b|bit|B)$`)
)

func refuseConstraint(format string, args ...any) error {
	return createError(ErrFlavorImageConstraint, format, args...)
}

// guestConstraints reads the flavor's hw: extra specs beside the hw_
// properties of the boot image.
type guestConstraints struct {
	flavor     domain.InstanceFlavor
	properties map[string]string
	image      guestImage
}

// guestImage names the image the properties come from. Both fields are empty
// for a root volume and for an existing server.
type guestImage struct {
	id   string
	name *string
}

func (c guestConstraints) of(image guestImage) guestConstraints {
	c.image = image
	return c
}

func newGuestConstraints(flavor domain.InstanceFlavor, meta *domain.ImageMeta) guestConstraints {
	constraints := guestConstraints{flavor: flavor}
	if meta != nil {
		constraints.properties = meta.Properties
	}
	return constraints
}

func (c guestConstraints) spec(key string) string { return c.flavor.ExtraSpecs["hw:"+key] }

func (c guestConstraints) property(key string) string { return c.properties["hw_"+key] }

// choice returns the property when it is one of the allowed values. Nova
// refuses any other value while it reads the image, before these checks.
func (c guestConstraints) choice(key string, allowed []string) string {
	if value := c.property(key); slices.Contains(allowed, value) {
		return value
	}
	return ""
}

func (c guestConstraints) number(key string) (int, bool) { return pythonInt(c.property(key)) }

// flags returns the boolean values the flavor and the image set, if any.
func (c guestConstraints) flags(key string) (flavor, image *bool) {
	if value, ok := c.flavor.ExtraSpecs["hw:"+key]; ok {
		flag := boolFromString(value)
		flavor = &flag
	}
	if value, ok := c.properties["hw_"+key]; ok {
		flag := boolFromString(value)
		image = &flag
	}
	return flavor, image
}

func pythonBool(value bool) string {
	if value {
		return "True"
	}
	return "False"
}

// pythonTuple writes the values as Python prints a tuple of strings.
func pythonTuple(values []string) string {
	return "('" + strings.Join(values, "', '") + "')"
}

// checkGuestTopology follows the checks Nova makes while it builds the
// instance options: the guest NUMA topology, then the flavor's PCI requests.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1161-L1182
func (c guestConstraints) checkGuestTopology() error {
	if _, err := c.numaConstraints(); err != nil {
		return err
	}
	return c.checkPCIRequests()
}

// numaConstraints validates the guest NUMA topology and returns it, or nil for
// a guest without one.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2387-L2600
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L704-L731
func (c guestConstraints) numaConstraints() (*guestTopology, error) {
	imageCPUs, imageMemory, err := c.imageNodes()
	if err != nil {
		return nil, err
	}
	choice, err := c.cpuPolicy()
	if err != nil {
		return nil, err
	}
	nodes, err := c.nodeCount()
	if err != nil {
		return nil, err
	}
	pages, err := c.pageSize()
	if err != nil {
		return nil, err
	}
	if err := c.checkLockedMemory(); err != nil {
		return nil, err
	}
	persistentMemory := strings.Trim(c.spec("pmem"), ", \t\r\n") != ""
	if nodes == 0 && !pages.requested && !persistentMemory && !choice.pinned() {
		return nil, nil
	}
	dedicated, err := c.pinnedCPUs(choice.policy)
	if err != nil {
		return nil, err
	}
	cells, err := c.guestCells(max(nodes, 1), dedicated, imageCPUs, imageMemory)
	if err != nil {
		return nil, err
	}
	return &guestTopology{cells: cells, pages: pages, policies: choice}, nil
}

func (c guestConstraints) imageNodes() ([]cpuSet, []int, error) {
	var cpus []cpuSet
	for node := range numaNodesMax {
		value, ok := c.properties["hw_numa_cpus."+strconv.Itoa(node)]
		if !ok {
			break
		}
		set, err := parseCPUSet(value)
		if err != nil {
			return nil, nil, err
		}
		cpus = append(cpus, set)
	}
	var memory []int
	for node := range numaNodesMax {
		value, ok := c.properties["hw_numa_mem."+strconv.Itoa(node)]
		if !ok {
			break
		}
		size, valid := pythonInt(value)
		if !valid {
			return nil, nil, createError(ErrImageMetadata,
				"Invalid image metadata. Error: invalid literal for int() with base 10: %s", pythontext.Repr(value))
		}
		memory = append(memory, size)
	}
	return cpus, memory, nil
}

type cpuPolicyChoice struct{ policy, thread string }

func (c cpuPolicyChoice) pinned() bool {
	return c.policy == cpuPolicyDedicated || c.policy == cpuPolicyMixed
}

// cpuPolicy validates the CPU policies together and returns those that apply.
func (c guestConstraints) cpuPolicy() (cpuPolicyChoice, error) {
	policy, err := c.requestedCPUPolicy()
	if err != nil {
		return cpuPolicyChoice{}, err
	}
	threads, err := c.requestedThreadPolicy()
	if err != nil {
		return cpuPolicyChoice{}, err
	}
	realtime, err := c.realtimeCPUs()
	if err != nil {
		return cpuPolicyChoice{}, err
	}
	dedicated, err := c.dedicatedCPUs()
	if err != nil {
		return cpuPolicyChoice{}, err
	}
	emulator, err := c.emulatorThreads()
	if err != nil {
		return cpuPolicyChoice{}, err
	}
	if policy, err = c.resourceCPUPolicy(policy, emulator); err != nil {
		return cpuPolicyChoice{}, err
	}
	if trait := c.hyperthreading(); trait != "" {
		if threads != "" {
			return cpuPolicyChoice{}, refuseConstraint(
				"It is not possible to use the 'trait:HW_CPU_HYPERTHREADING' extra spec " +
					"in combination with the 'hw:cpu_thread_policy' extra spec or 'hw_cpu_thread_policy' image " +
					"metadata property; use one or the other")
		}
		switch trait {
		case "forbidden":
			threads = "isolate"
		case "required":
			threads = "require"
		}
	}

	switch policy {
	case cpuPolicyDedicated:
		if dedicated != nil {
			return cpuPolicyChoice{}, refuseConstraint("Cannot specify 'hw:cpu_dedicated_mask' without the 'mixed' policy.")
		}
	case cpuPolicyMixed:
		if (realtime == nil) == (dedicated == nil) {
			return cpuPolicyChoice{}, refuseConstraint(
				"Dedicated CPU set can be specified from either 'hw:cpu_dedicated_mask' or " +
					"'hw:cpu_realtime_mask' when using 'mixed' CPU policy. 'hw:cpu_dedicated_mask' and " +
					"'hw:cpu_realtime_mask' can not be specified at the same time, or be specified with none of them.")
		}
	default:
		switch {
		case threads != "":
			return cpuPolicyChoice{}, refuseConstraint(
				"Cannot set cpu thread pinning policy in a non dedicated cpu pinning policy")
		case emulator == emulatorThreadsIsolate:
			return cpuPolicyChoice{}, refuseConstraint(
				"An isolated CPU emulator threads option requires a dedicated CPU policy option.")
		case dedicated != nil:
			return cpuPolicyChoice{}, refuseConstraint("Cannot specify 'hw:cpu_dedicated_mask' without the 'mixed' policy.")
		case realtime != nil:
			return cpuPolicyChoice{}, refuseConstraint("Cannot set realtime policy in a non dedicated cpu pinning policy")
		}
	}
	return cpuPolicyChoice{policy: policy, thread: threads}, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1776-L1823
func (c guestConstraints) requestedCPUPolicy() (string, error) {
	flavor, image := c.spec("cpu_policy"), c.choice("cpu_policy", cpuPolicies)
	if flavor == "" {
		return image, nil
	}
	if !slices.Contains(cpuPolicies, flavor) {
		return "", refuseConstraint("CPU policy requested from 'flavor extra specs' is invalid, given: '%s', "+
			"available: '%s'.", flavor, pythonTuple(cpuPolicies))
	}
	if flavor == cpuPolicyMixed && image == cpuPolicyDedicated ||
		flavor == cpuPolicyShared && (image == cpuPolicyMixed || image == cpuPolicyDedicated) {
		return "", refuseConstraint("Image property 'hw_cpu_policy' is not permitted to override CPU pinning " +
			"policy set against the flavor")
	}
	return flavor, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1827-L1865
func (c guestConstraints) requestedThreadPolicy() (string, error) {
	flavor, image := c.spec("cpu_thread_policy"), c.choice("cpu_thread_policy", cpuThreadPolicies)
	if flavor == "" {
		return image, nil
	}
	if !slices.Contains(cpuThreadPolicies, flavor) {
		return "", refuseConstraint("CPU thread policy requested from 'flavor extra specs' is invalid, given: '%s', "+
			"available: '%s'.", flavor, pythonTuple(cpuThreadPolicies))
	}
	if flavor != "prefer" && image != "" && image != flavor {
		return "", refuseConstraint("Image property 'hw_cpu_thread_policy' is not permitted to override CPU " +
			"thread pinning policy set against the flavor")
	}
	return flavor, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2034-L2078
func (c guestConstraints) realtimeCPUs() (cpuSet, error) {
	if !boolFromString(c.spec("cpu_realtime")) {
		return nil, nil
	}
	all := flavorCPUs(c.flavor.VCPUs)
	realtime := all
	mask := c.property("cpu_realtime_mask")
	if mask == "" {
		mask = c.spec("cpu_realtime_mask")
	}
	if mask != "" {
		var err error
		if realtime, err = parseCPUMask(mask, c.flavor.VCPUs); err != nil {
			return nil, err
		}
	}
	const invalid = "Use of realtime CPUs requires either one or more non-realtime CPU(s) or " +
		"offloaded emulator threads."
	if len(realtime) == 0 {
		return nil, refuseConstraint(invalid)
	}
	emulator, err := c.emulatorThreads()
	if err != nil {
		return nil, err
	}
	if emulator == "" && slices.Equal(realtime, all) {
		return nil, refuseConstraint(invalid)
	}
	if !realtime.within(all) {
		return nil, refuseConstraint("Realtime policy vCPU(s) mask is configured with RT vCPUs that are not a " +
			"subset of the vCPUs in the flavor. See hw:cpu_realtime_mask or hw_cpu_realtime_mask")
	}
	return realtime, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2003-L2030
func (c guestConstraints) dedicatedCPUs() (cpuSet, error) {
	mask := c.spec("cpu_dedicated_mask")
	if mask == "" {
		return nil, nil
	}
	dedicated, err := parseCPUMask(mask, c.flavor.VCPUs)
	if err != nil {
		return nil, err
	}
	all := flavorCPUs(c.flavor.VCPUs)
	if len(dedicated) == 0 || all.within(dedicated) {
		return nil, refuseConstraint("Mixed instance must have at least 1 pinned vCPU and 1 unpinned vCPU. " +
			"See 'hw:cpu_dedicated_mask'.")
	}
	if !dedicated.within(all) {
		return nil, refuseConstraint("Mixed instance dedicated vCPU(s) mask is not a subset of vCPUs in the " +
			"flavor. See \"hw:cpu_dedicated_mask\"")
	}
	return dedicated, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2081-L2101
func (c guestConstraints) emulatorThreads() (string, error) {
	policy := c.spec("emulator_threads_policy")
	if policy != "" && !slices.Contains(emulatorPolicies, policy) {
		return "", refuseConstraint("CPU emulator threads option requested is invalid, given: '%s', available: '%s'.",
			policy, pythonTuple(emulatorPolicies))
	}
	return policy, nil
}

// resourceCPUPolicy applies the CPU policy implied by explicit resource requests.
func (c guestConstraints) resourceCPUPolicy(policy, emulator string) (string, error) {
	shared, pinned := 0, 0
	for key, value := range c.flavor.ExtraSpecs {
		amount, ok := pythonInt(value)
		if !ok {
			continue
		}
		if vcpuResource.MatchString(key) {
			shared += amount
		}
		if pcpuResource.MatchString(key) {
			pinned += amount
		}
	}
	switch {
	case shared == 0 && pinned == 0:
		return policy, nil
	case policy != "":
		return "", refuseConstraint("It is not possible to use the 'resources:VCPU' or 'resources:PCPU' extra specs " +
			"in combination with the 'hw:cpu_policy' extra spec or 'hw_cpu_policy' image metadata property; " +
			"use one or the other")
	case shared != 0 && pinned != 0:
		return "", refuseConstraint("It is not possible to specify both 'resources:VCPU' and 'resources:PCPU' " +
			"extra specs; use one or the other")
	case shared != 0:
		return cpuPolicyShared, nil
	case emulator == emulatorThreadsIsolate && pinned != c.flavor.VCPUs+1:
		return "", refuseConstraint("You have requested 'hw:emulator_threads_policy=isolate' but have not " +
			"requested sufficient PCPUs to handle this policy; you must allocate exactly flavor.vcpus + 1 PCPUs.")
	case emulator != emulatorThreadsIsolate && pinned != c.flavor.VCPUs:
		return "", refuseConstraint("There is a mismatch between the number of PCPUs requested via " +
			"'resourcesNN:PCPU' and the flavor); you must allocate exactly flavor.vcpus PCPUs")
	}
	return cpuPolicyDedicated, nil
}

func (c guestConstraints) hyperthreading() string {
	for key, value := range c.flavor.ExtraSpecs {
		if hyperthreadingTrait.MatchString(key) {
			return value
		}
	}
	if c.properties["trait:HW_CPU_HYPERTHREADING"] == "required" {
		return "required"
	}
	return ""
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1747-L1772
func (c guestConstraints) nodeCount() (int, error) {
	flavor := c.spec("numa_nodes")
	image, inImage := c.number("numa_nodes")
	if flavor != "" && image != 0 {
		return 0, refuseNUMAOverride("hw_numa_nodes")
	}
	nodes := flavor
	if nodes == "" {
		if !inImage {
			return 0, nil
		}
		nodes = strconv.Itoa(image)
	}
	// Nova accepts only the canonical spelling here, unlike Python's int.
	count, _ := pythonInt(nodes)
	if canonical, ok := integers.Parse(nodes); !ok || canonical != nodes || count < 1 {
		return 0, refuseConstraint("The property 'numa_nodes' cannot be '%s'. It must be a number greater than 0", nodes)
	}
	return count, nil
}

func refuseNUMAOverride(property string) error {
	return refuseConstraint("Image property '%s' is not permitted to override NUMA configuration set against "+
		"the flavor", property)
}

// pageSize returns the memory page size the guest asks for.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1549-L1602
func (c guestConstraints) pageSize() (memoryPages, error) {
	flavor, image := c.spec("mem_page_size"), c.property("mem_page_size")
	if flavor == "" {
		if image != "" {
			return memoryPages{}, refuseConstraint("Page size %s forbidden against '<empty>'", image)
		}
		return memoryPages{}, nil
	}
	requested, err := parsePageSize(flavor)
	if err != nil || image == "" {
		return requested, err
	}
	if flavor != "any" && flavor != "large" {
		return memoryPages{}, refuseConstraint("Page size %s forbidden against '%s'", image, flavor)
	}
	return parsePageSize(image)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1617-L1680
func (c guestConstraints) checkLockedMemory() error {
	flavor, image := c.flags("locked_memory")
	if flavor != nil && image != nil && *flavor != *image {
		return refuseConstraint("locked_memory value in image (%s) and flavor (%s) conflict. A consistent value is "+
			"expected if both specified.", pythonBool(*image), pythonBool(*flavor))
	}
	locked := flavor != nil && *flavor || image != nil && *image
	if locked && c.spec("mem_page_size") == "" && c.property("mem_page_size") == "" {
		return refuseConstraint("locked_memory value in image or flavor is forbidden when mem_page_size is not set.")
	}
	if locked {
		return nil
	}
	_, err := c.memoryEncryption()
	return err
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1683-L1744
func (c guestConstraints) guestCells(
	nodes int, dedicated cpuSet, imageCPUs []cpuSet, imageMemory []int,
) ([]guestCell, error) {
	var cpus []cpuSet
	for node := range numaNodesMax {
		value, ok := c.flavor.ExtraSpecs["hw:numa_cpus."+strconv.Itoa(node)]
		if !ok {
			break
		}
		set, err := parseCPUSet(value)
		if err != nil {
			return nil, err
		}
		cpus = append(cpus, set)
	}
	if cpus == nil {
		cpus = imageCPUs
	} else if imageCPUs != nil {
		return nil, refuseNUMAOverride("hw_numa_cpus")
	}
	var memory []int
	for node := range numaNodesMax {
		value, ok := c.flavor.ExtraSpecs["hw:numa_mem."+strconv.Itoa(node)]
		if !ok {
			break
		}
		size, valid := pythonInt(value)
		if !valid {
			return nil, ErrExtraSpecNumber
		}
		memory = append(memory, size)
	}
	if memory == nil {
		memory = imageMemory
	} else if imageMemory != nil {
		return nil, refuseNUMAOverride("hw_numa_mem")
	}

	if cpus == nil && memory == nil {
		if c.flavor.VCPUs%nodes > 0 || c.flavor.RAMMiB%nodes > 0 {
			return nil, refuseConstraint("Instance CPUs and/or memory cannot be evenly distributed across instance " +
				"NUMA nodes. Explicit assignment of CPUs and memory to nodes is required")
		}
		return c.spreadCells(nodes, dedicated), nil
	}
	if len(cpus) != nodes || len(memory) != nodes {
		return nil, refuseConstraint("CPU and memory allocation must be provided for all NUMA nodes")
	}
	return c.assignedCells(dedicated, cpus, memory)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1901-L1955
func (c guestConstraints) assignedCells(dedicated cpuSet, cpus []cpuSet, memory []int) ([]guestCell, error) {
	available, total := flavorCPUs(c.flavor.VCPUs), 0
	cells := make([]guestCell, len(cpus))
	for node, assigned := range cpus {
		if refused := assigned.minus(available); len(refused) > 0 {
			cpu := refused[0].first
			if cpu >= c.flavor.VCPUs {
				return nil, refuseConstraint("CPU number %d is larger than max %d", cpu, c.flavor.VCPUs-1)
			}
			return nil, refuseConstraint("CPU number %d is assigned to two nodes", cpu)
		}
		available = available.minus(assigned)
		total += memory[node]
		cells[node] = newGuestCell(assigned, dedicated, memory[node])
	}
	if len(available) > 0 {
		return nil, refuseConstraint("CPU number %s is not assigned to any node", available)
	}
	if total != c.flavor.RAMMiB {
		return nil, refuseConstraint("%d MB of memory assigned, but expected %d MB", total, c.flavor.RAMMiB)
	}
	return cells, nil
}

// checkPCIRequests checks the PCI affinity policy and the flavor's PCI aliases.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2105-L2127
func (c guestConstraints) checkPCIRequests() error {
	flavor := c.spec("pci_numa_affinity_policy")
	image := c.choice("pci_numa_affinity_policy", pciAffinityPolicies)
	if flavor != "" && image != "" && flavor != image {
		return createError(ErrPCINUMAAffinityImage, "Image property 'hw_pci_numa_affinity_policy' is not permitted "+
			"to override the 'hw:pci_numa_affinity_policy' flavor extra spec.")
	}
	if flavor != "" && !slices.Contains(pciAffinityPolicies, flavor) {
		return ErrPCINUMAAffinity
	}
	return c.checkPCIAliases()
}

// checkPCIAliases resolves the flavor's PCI aliases. SandStack configures
// none, as Nova does by default, so every name is undefined.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/pci/request.py#L237-L266
func (c guestConstraints) checkPCIAliases() error {
	aliases, ok := c.flavor.ExtraSpecs["pci_passthrough:alias"]
	if !ok {
		return nil
	}
	first, _, _ := strings.Cut(aliases, ",")
	parts := strings.Split(first, ":")
	if len(parts) != 2 {
		return ErrExtraSpecNumber
	}
	return refuseConstraint("PCI alias %s is not defined", pythontext.TrimSpace(parts[0]))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2230-L2281
func (c guestConstraints) checkPackedRing() error {
	flavor, image := c.flags("virtio_packed_ring")
	if flavor == nil || image == nil || *flavor == *image {
		return nil
	}
	return refuseConstraint("Flavor has hw:virtio_packed_ring extra spec explicitly set to %s, conflicting with "+
		"image which has hw_virtio_packed_ring explicitly set to %s.", pythonBool(*flavor), pythonBool(*image))
}

// checkGuestDevices follows the checks Nova makes after the disk sizes. A
// nil imageName stands for the metadata of a root volume or of an existing
// server, which names no image. Creation has already read the image properties
// and the realtime mask; a rebuild has not.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L920-L952
func (c guestConstraints) checkGuestDevices(imageName *string) error {
	if err := c.checkImageProperties(); err != nil {
		return err
	}
	if _, err := c.memoryEncryption(); err != nil {
		return err
	}
	if err := c.checkFlagConflict("pmu", imageName); err != nil {
		return err
	}
	if err := c.checkSerialPorts(); err != nil {
		return err
	}
	if _, err := c.realtimeCPUs(); err != nil {
		return err
	}
	if err := c.checkCPUTopology(); err != nil {
		return err
	}
	if c.flavor.VCPUs < 2 {
		return nil
	}
	return c.checkFlagConflict("vif_multiqueue_enabled", imageName)
}

// checkFlagConflict names the image in its refusal, so Nova fails instead when
// the metadata has no name to load.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2130-L2227
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/base.py#L832-L840
func (c guestConstraints) checkFlagConflict(key string, imageName *string) error {
	flavor, image := c.flags(key)
	if flavor == nil || image == nil || *flavor == *image {
		return nil
	}
	if imageName == nil {
		return ErrImageNameMissing
	}
	return refuseConstraint("Flavor %s has hw:%s extra spec explicitly set to %s, conflicting with image %s which "+
		"has hw_%s explicitly set to %s.", c.flavor.Name, key, pythonBool(*flavor), *imageName, key, pythonBool(*image))
}

// ErrGuestSetting is a flavor's setting that Nova's API does not expect.
var ErrGuestSetting = errors.New("invalid guest setting")

// uniqueSetting returns the text that the flavor and the image agree on.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1360-L1394
func (c guestConstraints) uniqueSetting(key string, imageName *string) (string, error) {
	return c.uniquePrefixed("hw", key, imageName)
}

func (c guestConstraints) uniquePrefixed(prefix, key string, imageName *string) (string, error) {
	flavor, image := c.flavor.ExtraSpecs[prefix+":"+key], c.properties[prefix+"_"+key]
	if flavor == "" || image == "" || flavor == image {
		return cmp.Or(flavor, image), nil
	}
	if imageName == nil {
		return "", ErrImageNameMissing
	}
	return "", refuseConstraint("Flavor %[1]s has %[2]s:%[3]s extra spec explicitly set to %[4]s, conflicting with "+
		"image %[5]s which has %[2]s_%[3]s explicitly set to %[6]s.", c.flavor.Name, prefix, key, flavor, *imageName, image)
}

// checkSoundModel runs after the other image checks of a create or a rebuild.
// A resize leaves a conflict to the scheduler.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L3191-L3212
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1074-L1091
func (c guestConstraints) checkSoundModel(imageName *string) error {
	model, err := c.uniqueSetting("sound_model", imageName)
	if err == nil && model != "" && !slices.Contains(soundModels, model) {
		return ErrGuestSetting
	}
	return err
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L444-L485
func (c guestConstraints) checkSerialPorts() error {
	flavor := c.spec("serial_port_count")
	if flavor == "" {
		return nil
	}
	limit, ok := pythonInt(flavor)
	if !ok {
		return refuseConstraint(
			"Number of serial ports specified in flavor is invalid: expected an integer, got '%s'", flavor)
	}
	if image, _ := c.number("serial_port_count"); limit != 0 && image != 0 && image > limit {
		return refuseConstraint("Forbidden to exceed flavor value of number of serial ports passed in image meta.")
	}
	return nil
}

type cpuTopology struct{ sockets, cores, threads int }

func (t cpuTopology) exceeds(limit cpuTopology) bool {
	return t.sockets > limit.sockets || t.cores > limit.cores || t.threads > limit.threads
}

// or fills the values t leaves unset from other.
func (t cpuTopology) or(other cpuTopology) cpuTopology {
	fill := func(value, fallback int) int {
		if value == 0 {
			return fallback
		}
		return value
	}
	return cpuTopology{
		fill(t.sockets, other.sockets), fill(t.cores, other.cores), fill(t.threads, other.threads),
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L532-L681
func (c guestConstraints) checkCPUTopology() error {
	unlimited := cpuTopology{65536, 65536, 65536}
	flavorLimit, err := c.flavorTopology("cpu_max_")
	if err != nil {
		return err
	}
	imageLimit := c.imageTopology("cpu_max_")
	if imageLimit.exceeds(flavorLimit.or(imageLimit)) {
		return refuseConstraint("Image vCPU topology limits (sockets=%d, cores=%d, threads=%d) exceeds the limits of "+
			"the flavor (sockets=%d, cores=%d, threads=%d)",
			imageLimit.sockets, imageLimit.cores, imageLimit.threads,
			flavorLimit.sockets, flavorLimit.cores, flavorLimit.threads)
	}
	limit := imageLimit.or(flavorLimit).or(unlimited)
	if _, err := c.flavorTopology("cpu_"); err != nil {
		return err
	}
	if image := c.imageTopology("cpu_"); image.exceeds(limit) {
		return refuseConstraint("Image vCPU topology (sockets=%d, cores=%d, threads=%d) exceeds the limits of the "+
			"flavor or image (sockets=%d, cores=%d, threads=%d)",
			image.sockets, image.cores, image.threads, limit.sockets, limit.cores, limit.threads)
	}
	return nil
}

func (c guestConstraints) flavorTopology(prefix string) (cpuTopology, error) {
	var values [3]int
	for i, part := range []string{"sockets", "cores", "threads"} {
		text, ok := c.flavor.ExtraSpecs["hw:"+prefix+part]
		if !ok {
			continue
		}
		if values[i], ok = pythonInt(text); !ok {
			return cpuTopology{}, refuseConstraint(
				"Invalid flavor extra spec. Error: invalid literal for int() with base 10: %s", pythontext.Repr(text))
		}
	}
	return cpuTopology{values[0], values[1], values[2]}, nil
}

func (c guestConstraints) imageTopology(prefix string) cpuTopology {
	sockets, _ := c.number(prefix + "sockets")
	cores, _ := c.number(prefix + "cores")
	threads, _ := c.number(prefix + "threads")
	return cpuTopology{sockets, cores, threads}
}
