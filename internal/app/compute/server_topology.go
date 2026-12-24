package compute

import (
	"slices"
	"strconv"
)

// The sandbox host has one thread per core and offers pages of 4 KiB and 2 MiB.
const (
	smallPageKiB = 4
	largePageKiB = 2048
)

// unclaimedNode is the host node Nova stores when it aborts a claim.
const unclaimedNode = -1

// requestedPages are the numbers Nova stores for a page size keyword until a
// host chooses the size.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L42-L44
var requestedPages = map[string]int{"small": -1, "large": -2, "any": -3}

// ServerTopology is a server's NUMA topology. PageSizeKiB is nil when the
// server requests no page size.
type ServerTopology struct {
	Nodes       []ServerNode
	PageSizeKiB *int
}

type ServerNode struct {
	CPUs      []int
	MemoryMiB int
	HostNode  int
	// Pinning maps each dedicated guest CPU to a host CPU.
	Pinning map[int]int
}

// ServerTopology places guest node N on host node N and pins guest CPU N to
// host CPU N. Shelving keeps the placement. A server that no host has claimed
// still has the topology of its request, and a failed claim clears the host's part.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1155-L1330
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L631-L639
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/instance_numa.py#L134-L141
func (s *Service) ServerTopology(projectID, serverID string) (ServerTopology, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.servers[serverID]
	if !ok || record.server.ProjectID != projectID {
		return ServerTopology{}, false
	}
	guest, err := newGuestConstraints(record.server.Flavor, record.server.ImageMeta).numaConstraints()
	if err != nil || guest == nil {
		return ServerTopology{}, true
	}
	claimed := !record.server.LaunchedAt.IsZero() || record.claimAborted
	var topology ServerTopology
	for index, cell := range guest.cells {
		topology.PageSizeKiB = guest.pages.requestedSize()
		if claimed {
			topology.PageSizeKiB = guest.pages.selected(cell.memory)
		}
		node := ServerNode{
			CPUs: append(cell.shared.numbers(), cell.dedicated.numbers()...), MemoryMiB: cell.memory,
			HostNode: index, Pinning: map[int]int{},
		}
		slices.Sort(node.CPUs)
		switch {
		case record.claimAborted:
			node.HostNode = unclaimedNode
		case claimed:
			for _, cpu := range cell.dedicated.numbers() {
				node.Pinning[cpu] = cpu
			}
		}
		topology.Nodes = append(topology.Nodes, node)
	}
	return topology, true
}

// selected is the page size the host backs a node's memory with. A request for
// any pages takes the largest size that divides the memory.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L839-L865
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/numa.py#L151-L168
func (p memoryPages) selected(memoryMiB int) *int {
	size := largePageKiB
	switch {
	case p.size == "small", p.size == "any" && memoryMiB*1024%largePageKiB != 0:
		size = smallPageKiB
	case p.size != "large" && p.size != "any":
		return p.requestedSize()
	}
	return &size
}

// requestedSize is the page size as Nova stores it before a host claims the
// server.
func (p memoryPages) requestedSize() *int {
	if size, ok := requestedPages[p.size]; ok {
		return &size
	}
	size, err := strconv.Atoi(p.size)
	if err != nil || !p.requested {
		return nil
	}
	return &size
}

func (s cpuSet) numbers() []int {
	cpus := []int{}
	for _, span := range s {
		for cpu := span.first; cpu <= span.last; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	return cpus
}
