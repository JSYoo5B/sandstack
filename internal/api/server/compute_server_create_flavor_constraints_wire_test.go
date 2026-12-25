package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type flavorConstraintFixture struct {
	instance *httptest.Server
	clients  bootClients
	token    string
	admin    string
}

func newFlavorConstraintFixture(t *testing.T) flavorConstraintFixture {
	t.Helper()
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	return flavorConstraintFixture{
		instance: instance, clients: clients,
		token: clients.compute.ProviderClient.Token(), admin: issueAdminToken(t, instance, "").ID,
	}
}

// flavor creates a flavor with 4 VCPUs and 512 MB. Extra specs are written
// below 2.86, which stores values that later versions refuse.
func (f flavorConstraintFixture) flavor(t *testing.T, id string, specs map[string]string) {
	t.Helper()
	createWireFlavor(t, f.instance, f.admin,
		`{"flavor":{"id":"`+id+`","name":"`+id+`-name","ram":512,"vcpus":4,"disk":1}}`)
	if len(specs) == 0 {
		return
	}
	encoded, err := json.Marshal(map[string]any{"extra_specs": specs})
	require.NoError(t, err)
	status, _, body := flavorCall(t, f.instance, f.admin, "", http.MethodPost,
		"/flavors/"+id+"/os-extra_specs", string(encoded))
	require.Equal(t, http.StatusOK, status, "%s", body)
}

func (f flavorConstraintFixture) setImage(t *testing.T, properties map[string]string) {
	t.Helper()
	for name, value := range properties {
		addImageProperty(t, f.instance, f.token, name, value)
	}
}

func (f flavorConstraintFixture) clearImage(t *testing.T, properties map[string]string) {
	t.Helper()
	for name := range properties {
		status, _, body := request(t, f.instance, http.MethodPatch, imagesPath+"/"+fixtureImageID,
			fmt.Sprintf(`[{"op":"remove","path":"/%s"}]`, name), map[string]string{
				"X-Auth-Token": f.token, "Content-Type": "application/openstack-images-v2.1-json-patch",
			})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
}

func (f flavorConstraintFixture) boot(t *testing.T, flavorID string) (int, http.Header, []byte) {
	t.Helper()
	return computeVersionCall(t, f.instance, f.token, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"`+flavorID+`","imageRef":"`+fixtureImageID+`"}}`)
}

type (
	specs           = map[string]string
	constraintsCase struct {
		name    string
		flavor  specs
		image   specs
		message string
	}
)

func runConstraintCases(t *testing.T, cases []constraintsCase) {
	t.Helper()
	fixture := newFlavorConstraintFixture(t)
	for i, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			id := fmt.Sprintf("constrained-%d", i)
			fixture.flavor(t, id, test.flavor)
			fixture.setImage(t, test.image)
			defer fixture.clearImage(t, test.image)

			status, headers, body := fixture.boot(t, id)

			if test.message == "" {
				assert.Equal(t, http.StatusAccepted, status, "%s", body)
				return
			}
			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1776-L2101
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2387-L2530
func TestNovaServerCreateChecksCPUPolicyWire(t *testing.T) {
	const (
		unpinnedMask = "Cannot specify 'hw:cpu_dedicated_mask' without the 'mixed' policy."
		mixedMask    = "Dedicated CPU set can be specified from either 'hw:cpu_dedicated_mask' or " +
			"'hw:cpu_realtime_mask' when using 'mixed' CPU policy. 'hw:cpu_dedicated_mask' and " +
			"'hw:cpu_realtime_mask' can not be specified at the same time, or be specified with none of them."
		pinning = "Image property 'hw_cpu_policy' is not permitted to override CPU pinning policy set against " +
			"the flavor"
		realtime = "Use of realtime CPUs requires either one or more non-realtime CPU(s) or offloaded " +
			"emulator threads."
		resources = "It is not possible to use the 'resources:VCPU' or 'resources:PCPU' extra specs in " +
			"combination with the 'hw:cpu_policy' extra spec or 'hw_cpu_policy' image metadata property; " +
			"use one or the other"
	)
	runConstraintCases(t, []constraintsCase{
		{"unknown policy", specs{"hw:cpu_policy": "bogus"}, nil, "CPU policy requested from 'flavor extra specs' is " +
			"invalid, given: 'bogus', available: '('dedicated', 'shared', 'mixed')'."},
		{"unknown thread policy", specs{"hw:cpu_thread_policy": "bogus"}, nil, "CPU thread policy requested from " +
			"'flavor extra specs' is invalid, given: 'bogus', available: '('prefer', 'isolate', 'require')'."},
		{"unknown emulator policy", specs{"hw:emulator_threads_policy": "bogus"}, nil, "CPU emulator threads option " +
			"requested is invalid, given: 'bogus', available: '('share', 'isolate')'."},
		{"image pins shared", specs{"hw:cpu_policy": "shared"}, specs{"hw_cpu_policy": "dedicated"}, pinning},
		{"image mixes shared", specs{"hw:cpu_policy": "shared"}, specs{"hw_cpu_policy": "mixed"}, pinning},
		{"image pins mixed", specs{"hw:cpu_policy": "mixed"}, specs{"hw_cpu_policy": "dedicated"}, pinning},
		{
			"image changes threads", specs{"hw:cpu_policy": "dedicated", "hw:cpu_thread_policy": "isolate"},
			specs{"hw_cpu_thread_policy": "require"}, "Image property 'hw_cpu_thread_policy' is not permitted to " +
				"override CPU thread pinning policy set against the flavor",
		},
		{"image threads alone", nil, specs{"hw_cpu_thread_policy": "require"},
			"Cannot set cpu thread pinning policy in a non dedicated cpu pinning policy"},
		{"isolated emulator without pinning", specs{"hw:emulator_threads_policy": "isolate"}, nil,
			"An isolated CPU emulator threads option requires a dedicated CPU policy option."},
		{"mask without policy", specs{"hw:cpu_dedicated_mask": "0"}, nil, unpinnedMask},
		{"mask with pinning", specs{"hw:cpu_policy": "dedicated", "hw:cpu_dedicated_mask": "^0"}, nil, unpinnedMask},
		{"mixed without mask", specs{"hw:cpu_policy": "mixed"}, nil, mixedMask},
		{"mask of every CPU", specs{"hw:cpu_policy": "mixed", "hw:cpu_dedicated_mask": "0-3"}, nil,
			"Mixed instance must have at least 1 pinned vCPU and 1 unpinned vCPU. See 'hw:cpu_dedicated_mask'."},
		{"mask past the flavor", specs{"hw:cpu_policy": "mixed", "hw:cpu_dedicated_mask": "3-4"}, nil,
			"Mixed instance dedicated vCPU(s) mask is not a subset of vCPUs in the flavor. " +
				"See \"hw:cpu_dedicated_mask\""},
		{"realtime without pinning", specs{"hw:cpu_realtime": "yes", "hw:cpu_realtime_mask": "^0"}, nil,
			"Cannot set realtime policy in a non dedicated cpu pinning policy"},
		{"realtime on every CPU", specs{"hw:cpu_policy": "dedicated", "hw:cpu_realtime": "yes"}, nil, realtime},
		{"image realtime mask first", specs{
			"hw:cpu_policy": "dedicated", "hw:cpu_realtime": "yes", "hw:cpu_realtime_mask": "^0",
		}, specs{"hw_cpu_realtime_mask": "1-4"}, "Realtime policy vCPU(s) mask is configured with RT vCPUs that are " +
			"not a subset of the vCPUs in the flavor. See hw:cpu_realtime_mask or hw_cpu_realtime_mask"},
		{"resources beside policy", specs{"hw:cpu_policy": "dedicated", "resources:PCPU": "4"}, nil, resources},
		{"both CPU resources", specs{"resources:VCPU": "2", "resources1:PCPU": "2"}, nil, "It is not possible to " +
			"specify both 'resources:VCPU' and 'resources:PCPU' extra specs; use one or the other"},
		{"too few PCPUs", specs{"resources:PCPU": "3"}, nil, "There is a mismatch between the number of PCPUs " +
			"requested via 'resourcesNN:PCPU' and the flavor); you must allocate exactly flavor.vcpus PCPUs"},
		{"no PCPU for the emulator", specs{"resources:PCPU": "4", "hw:emulator_threads_policy": "isolate"}, nil,
			"You have requested 'hw:emulator_threads_policy=isolate' but have not requested sufficient PCPUs to " +
				"handle this policy; you must allocate exactly flavor.vcpus + 1 PCPUs."},
		{"trait beside thread policy", specs{
			"hw:cpu_policy": "dedicated", "hw:cpu_thread_policy": "prefer", "trait:HW_CPU_HYPERTHREADING": "required",
		}, nil, "It is not possible to use the 'trait:HW_CPU_HYPERTHREADING' extra spec in combination with the " +
			"'hw:cpu_thread_policy' extra spec or 'hw_cpu_thread_policy' image metadata property; use one or the other"},
		{"pinned", specs{"resources:PCPU": "4", "trait:HW_CPU_HYPERTHREADING": "forbidden"}, nil, ""},
		{"mixed", specs{"hw:cpu_policy": "mixed", "hw:cpu_dedicated_mask": "^0-1"}, nil, ""},
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1549-L1955
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/pci/request.py#L237-L250
func TestNovaServerCreateChecksGuestMemoryAndNodesWire(t *testing.T) {
	const (
		incomplete = "CPU and memory allocation must be provided for all NUMA nodes"
		override   = "Image property '%s' is not permitted to override NUMA configuration set against the flavor"
		nodeCount  = "The property 'numa_nodes' cannot be '%s'. It must be a number greater than 0"
	)
	twoNodes := func(cpus0, cpus1, memory0, memory1 string) specs {
		return specs{
			"hw:numa_nodes": "2", "hw:numa_cpus.0": cpus0, "hw:numa_cpus.1": cpus1,
			"hw:numa_mem.0": memory0, "hw:numa_mem.1": memory1,
		}
	}
	runConstraintCases(t, []constraintsCase{
		{"no nodes", specs{"hw:numa_nodes": "0"}, nil, fmt.Sprintf(nodeCount, "0")},
		{"signed nodes", specs{"hw:numa_nodes": "+2"}, nil, fmt.Sprintf(nodeCount, "+2")},
		{"nodes on both", specs{"hw:numa_nodes": "2"}, specs{"hw_numa_nodes": "2"},
			fmt.Sprintf(override, "hw_numa_nodes")},
		{"uneven nodes", nil, specs{"hw_numa_nodes": "3"}, "Instance CPUs and/or memory cannot be evenly distributed " +
			"across instance NUMA nodes. Explicit assignment of CPUs and memory to nodes is required"},
		{"CPUs without memory", specs{"hw:numa_nodes": "1", "hw:numa_cpus.0": "0-3"}, nil, incomplete},
		{"CPUs on both", specs{"hw:numa_nodes": "1", "hw:numa_cpus.0": "0-3", "hw:numa_mem.0": "512"},
			specs{"hw_numa_cpus.0": "0-3"}, fmt.Sprintf(override, "hw_numa_cpus")},
		{"memory on both", specs{"hw:numa_nodes": "1", "hw:numa_mem.0": "512"},
			specs{"hw_numa_mem.0": "512"}, fmt.Sprintf(override, "hw_numa_mem")},
		{"CPU past the flavor", twoNodes("0-1", "2-4", "256", "256"), nil, "CPU number 4 is larger than max 3"},
		{"CPU on two nodes", twoNodes("0-1", "1-3", "256", "256"), nil, "CPU number 1 is assigned to two nodes"},
		{"CPUs on no node", twoNodes("0", "1", "256", "256"), nil, "CPU number {2, 3} is not assigned to any node"},
		{"missing memory", twoNodes("0-1", "2-3", "256", "128"), nil, "384 MB of memory assigned, but expected 512 MB"},
		{"image memory not a number", nil, specs{"hw_numa_mem.0": "lots"},
			"Invalid image metadata. Error: invalid literal for int() with base 10: 'lots'"},
		{"unknown page size", specs{"hw:mem_page_size": "huge"}, nil, "Invalid memory page size 'huge'"},
		{"image page size alone", nil, specs{"hw_mem_page_size": "large"},
			"Page size large forbidden against '<empty>'"},
		{"image page size over a fixed one", specs{"hw:mem_page_size": "2MB"}, specs{"hw_mem_page_size": "1GB"},
			"Page size 1GB forbidden against '2MB'"},
		{"unknown image page size", specs{"hw:mem_page_size": "any"}, specs{"hw_mem_page_size": "huge"},
			"Invalid memory page size 'huge'"},
		{"locked memory without page size", specs{"hw:locked_memory": "true"}, nil,
			"locked_memory value in image or flavor is forbidden when mem_page_size is not set."},
		{"locked memory conflict", specs{"hw:mem_page_size": "any", "hw:locked_memory": "true"},
			specs{"hw_locked_memory": "false"}, "locked_memory value in image (False) and flavor (True) conflict. " +
				"A consistent value is expected if both specified."},
		{"PCI alias", specs{"pci_passthrough:alias": " gpu :1,nic:2"}, nil, "PCI alias gpu is not defined"},
		{"CPU assignment without nodes", specs{"hw:numa_cpus.0": "9"}, nil, ""},
		{"two nodes", twoNodes("0-1", "2-3", "128", "384"), nil, ""},
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L920-L952
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L444-L681
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2130-L2281
func TestNovaServerCreateChecksGuestDevicesWire(t *testing.T) {
	runConstraintCases(t, []constraintsCase{
		{"packed ring", specs{"hw:virtio_packed_ring": "true"}, specs{"hw_virtio_packed_ring": "false"},
			"Flavor has hw:virtio_packed_ring extra spec explicitly set to True, conflicting with image which has " +
				"hw_virtio_packed_ring explicitly set to False."},
		{"serial ports not a number", specs{"hw:serial_port_count": "many"}, nil, "Number of serial ports specified " +
			"in flavor is invalid: expected an integer, got 'many'"},
		{"too many serial ports", specs{"hw:serial_port_count": "2"}, specs{"hw_serial_port_count": "3"},
			"Forbidden to exceed flavor value of number of serial ports passed in image meta."},
		{"topology not a number", specs{"hw:cpu_sockets": "two"}, nil,
			"Invalid flavor extra spec. Error: invalid literal for int() with base 10: 'two'"},
		{"image limit over the flavor", specs{"hw:cpu_max_sockets": "2"}, specs{"hw_cpu_max_sockets": "4"},
			"Image vCPU topology limits (sockets=4, cores=0, threads=0) exceeds the limits of the flavor " +
				"(sockets=2, cores=0, threads=0)"},
		{"image topology over the limit", specs{"hw:cpu_max_threads": "1"}, specs{"hw_cpu_threads": "2"},
			"Image vCPU topology (sockets=0, cores=0, threads=2) exceeds the limits of the flavor or image " +
				"(sockets=65536, cores=65536, threads=1)"},
		{"lower image topology", specs{"hw:cpu_max_sockets": "4"}, specs{"hw_cpu_max_sockets": "2"}, ""},
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2130-L2227
func TestNovaServerCreateNamesConflictingImageWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	status, _, body := request(t, fixture.instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "",
		map[string]string{"X-Auth-Token": fixture.token})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(body, &image))
	for _, key := range []string{"pmu", "vif_multiqueue_enabled"} {
		fixture.flavor(t, key, specs{"hw:" + key: "on"})
		fixture.setImage(t, specs{"hw_" + key: "no"})

		status, headers, body := fixture.boot(t, key)

		requireNovaMessage(t, http.StatusBadRequest, "badRequest",
			"Flavor "+key+"-name has hw:"+key+" extra spec explicitly set to True, conflicting with image "+
				image.Name+" which has hw_"+key+" explicitly set to False.", status, headers, body)
		fixture.clearImage(t, specs{"hw_" + key: "no"})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L773-L814
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L54-L92
func TestNovaServerCreateReportsUnlistedConstraintErrorsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	unexpected := func(class string) string {
		return "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ and attach the Nova API " +
			"log if possible.\n<class '" + class + "'>"
	}
	for i, test := range []struct {
		flavor specs
		class  string
	}{
		{specs{"hw:cpu_dedicated_mask": "3-1"}, "nova.exception.Invalid"},
		{specs{"hw:numa_nodes": "1", "hw:numa_mem.0": "half"}, "ValueError"},
		{specs{"pci_passthrough:alias": "gpu"}, "ValueError"},
		{specs{"hw:pci_numa_affinity_policy": "bogus"}, "nova.exception.InvalidPCINUMAAffinity"},
	} {
		id := fmt.Sprintf("unlisted-%d", i)
		fixture.flavor(t, id, test.flavor)

		status, headers, body := fixture.boot(t, id)

		requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
			unexpected(test.class), status, headers, body)
	}

	fixture.flavor(t, "affinity", specs{"hw:pci_numa_affinity_policy": "required"})
	fixture.setImage(t, specs{"hw_pci_numa_affinity_policy": "legacy"})
	status, headers, body := fixture.boot(t, "affinity")
	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"Image property 'hw_pci_numa_affinity_policy' is not permitted to override the "+
			"'hw:pci_numa_affinity_policy' flavor extra spec.", status, headers, body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1119-L1183
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1799-L1815
func TestNovaServerCreateConstraintOrderWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "both", specs{"hw:cpu_policy": "bogus", "hw:serial_port_count": "many"})
	fixture.flavor(t, "devices", specs{"hw:serial_port_count": "many"})
	create := func(flavorID, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"`+flavorID+`"`+fields+`}}`)
	}
	image := `,"imageRef":"` + fixtureImageID + `"`
	volume := `,"block_device_mapping_v2":[{"boot_index":0,"source_type":"volume","destination_type":"volume",` +
		`"uuid":"` + createBootableVolume(t, fixture.instance, fixture.clients.volume) + `"}]`
	const (
		policy = "CPU policy requested from 'flavor extra specs' is invalid, given: 'bogus', " +
			"available: '('dedicated', 'shared', 'mixed')'."
		ports = "Number of serial ports specified in flavor is invalid: expected an integer, got 'many'"
	)

	for _, test := range []struct{ flavorID, fields, message string }{
		{"both", image + `,"key_name":"missing"`, "Invalid key_name provided."},
		{"both", image, policy},
		{"both", volume, policy},
		{"devices", image, ports},
		{"devices", volume, ports},
	} {
		status, headers, body := create(test.flavorID, test.fields)

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L780-L952
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3927-L3945
func TestNovaRebuildChecksGuestSettingsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "guest", specs{"hw:serial_port_count": "2", "hw:virtio_packed_ring": "true"})
	status, _, body := fixture.boot(t, "guest")
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	action := "/servers/" + createdServerID(t, body) + "/action"
	rebuild := func() (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, action,
			`{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)
	}

	for _, test := range []struct {
		image   specs
		message string
	}{
		{
			specs{"hw_cpu_thread_policy": "require"},
			"Cannot set cpu thread pinning policy in a non dedicated cpu pinning policy",
		},
		{
			specs{"hw_cpu_thread_policy": "require", "hw_serial_port_count": "3"},
			"Forbidden to exceed flavor value of number of serial ports passed in image meta.",
		},
		{
			specs{"hw_virtio_packed_ring": "false", "hw_serial_port_count": "3"},
			"Flavor has hw:virtio_packed_ring extra spec explicitly set to True, conflicting with image which has " +
				"hw_virtio_packed_ring explicitly set to False.",
		},
		{specs{"hw_mem_page_size": "large"}, "Page size large forbidden against '<empty>'"},
	} {
		fixture.setImage(t, test.image)

		status, headers, body := rebuild()

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		fixture.clearImage(t, test.image)
	}

	fixture.setImage(t, specs{"hw_numa_cpus.0": "3-1"})
	status, _, body = rebuild()
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'nova.exception.Invalid'>")
}
