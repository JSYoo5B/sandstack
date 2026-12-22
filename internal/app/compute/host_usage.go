package compute

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"
)

var ErrHostNotMapped = errors.New("host is not mapped to any cell")

// HostServer is what one server on the host asks of it.
type HostServer struct {
	ProjectID string
	VCPUs     int
	MemoryMiB int
	DiskGiB   int
}

// MappedHost reports whether the name is the compute host.
func (s *Service) MappedHost(host string) bool {
	return host == ComputeHost && !s.computeHost.gone()
}

// HostUsage returns the compute node of the host and its servers from oldest
// to newest.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hosts.py#L196-L312
func (s *Service) HostUsage(host string) (Hypervisor, []HostServer, error) {
	if !s.MappedHost(host) {
		return Hypervisor{}, nil, ErrHostNotMapped
	}
	hypervisor := s.hypervisor()

	s.mu.RLock()
	defer s.mu.RUnlock()

	records := slices.SortedFunc(maps.Values(s.servers), func(a, b *serverRecord) int {
		return cmp.Or(a.server.CreatedAt.Compare(b.server.CreatedAt), strings.Compare(a.server.ID, b.server.ID))
	})
	var servers []HostServer
	for _, record := range records {
		server := record.server
		if !server.Placed {
			continue
		}
		flavor := server.Flavor.Flavor
		servers = append(servers, HostServer{
			ProjectID: server.ProjectID, VCPUs: flavor.VCPUs, MemoryMiB: flavor.RAMMiB,
			DiskGiB: flavor.DiskGiB + flavor.EphemeralGiB,
		})
	}
	return hypervisor, servers, nil
}
