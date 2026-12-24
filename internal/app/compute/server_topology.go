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
// host CPU N. Shelving keeps the placement.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1155-L1330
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
	topology := ServerTopology{PageSizeKiB: guest.pages.selected()}
	for index, cell := range guest.cells {
		node := ServerNode{
			CPUs: append(cell.shared.numbers(), cell.dedicated.numbers()...), MemoryMiB: cell.memory,
			HostNode: index, Pinning: map[int]int{},
		}
		slices.Sort(node.CPUs)
		for _, cpu := range cell.dedicated.numbers() {
			node.Pinning[cpu] = cpu
		}
		topology.Nodes = append(topology.Nodes, node)
	}
	return topology, true
}

// selected is the page size the host backs the request with. A request for
// large or any pages takes the largest size the host has.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L839-L865
func (p memoryPages) selected() *int {
	if !p.requested {
		return nil
	}
	size := 0
	switch p.size {
	case "small":
		size = smallPageKiB
	case "large", "any":
		size = largePageKiB
	default:
		parsed, err := strconv.Atoi(p.size)
		if err != nil {
			return nil
		}
		size = parsed
	}
	return &size
}

func (s cpuSet) numbers() []int {
	var cpus []int
	for _, span := range s {
		for cpu := span.first; cpu <= span.last; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	return cpus
}
