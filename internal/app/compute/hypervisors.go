package compute

import (
	"cmp"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	HypervisorID          = 1
	HypervisorUUID        = "5f2e9a77-3c1d-4b8e-a0f4-6d7c8e9b1a2f"
	HypervisorServiceID   = 1
	HypervisorServiceUUID = "8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"
)

var (
	ErrHypervisorNotFound          = errors.New("compute hypervisor not found")
	ErrHypervisorMarkerNotFound    = errors.New("compute hypervisor marker not found")
	ErrHypervisorUptimeUnsupported = errors.New("compute hypervisor uptime unsupported")
)

// Hypervisor is the compute node of the single compute host as Nova's fake
// virt driver reports it, with usage from the servers placed on the host.
type Hypervisor struct {
	ID                 int
	UUID               string
	Hostname           string
	Host               string
	ServiceID          int
	ServiceUUID        string
	ServiceDisabled    bool
	DisabledReason     *string
	ServiceForcedDown  bool
	Type               string
	Version            int
	HostIP             string
	VCPUs              int
	MemoryMiB          int
	LocalGiB           int
	VCPUsUsed          int
	MemoryMiBUsed      int
	LocalGiBUsed       int
	CurrentWorkload    int
	RunningVMs         int
	DiskAvailableLeast int
	Servers            []HypervisorServer
}

type HypervisorServer struct {
	ID   string
	Name string
}

func (h Hypervisor) FreeRAMMiB() int {
	return h.MemoryMiB - h.MemoryMiBUsed
}

func (h Hypervisor) FreeDiskGiB() int {
	return h.LocalGiB - h.LocalGiBUsed
}

// HypervisorQuery selects hypervisors by a hostname pattern or by page. A
// nil Limit leaves the page unbounded.
type HypervisorQuery struct {
	Pattern *string
	Marker  *string
	Limit   *int
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L136-L155
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/compute.py#L392-L393
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/netconf.py#L25-L26
const (
	fakeVCPUs             = 1000
	fakeMemoryMiB         = 800000
	fakeLocalGiB          = 600000
	fakeHypervisorType    = "fake"
	fakeHypervisorVersion = 1000
	hostIP                = "127.0.0.1"
	reservedHostMemoryMiB = 512
)

// ListHypervisors returns the compute nodes that match the query.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6708-L6764
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L779-L791
func (s *Service) ListHypervisors(query HypervisorQuery) ([]Hypervisor, error) {
	hypervisor := s.hypervisor()
	gone := s.computeHost.gone()
	if query.Pattern != nil {
		if gone || !likeSubstring(hypervisor.Hostname, *query.Pattern) {
			return nil, ErrHypervisorNotFound
		}
		return []Hypervisor{hypervisor}, nil
	}
	nodes := []Hypervisor{hypervisor}
	if query.Marker != nil {
		if gone || !hypervisor.identifiedBy(*query.Marker) {
			return nil, ErrHypervisorMarkerNotFound
		}
		nodes = nil
	}
	if gone {
		nodes = []Hypervisor{}
	}
	if query.Limit != nil && len(nodes) > *query.Limit {
		nodes = nodes[:*query.Limit]
	}
	return nodes, nil
}

// GetHypervisor returns the compute node with the integer ID or UUID.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6685-L6706
func (s *Service) GetHypervisor(id string) (Hypervisor, error) {
	hypervisor := s.hypervisor()
	if s.computeHost.gone() || !hypervisor.identifiedBy(id) {
		return Hypervisor{}, ErrHypervisorNotFound
	}
	return hypervisor, nil
}

// HypervisorUptime reports the uptime of the compute node's host. Nova's fake
// virt driver reports no uptime statistic and does not implement the call.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L381-L442
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/driver.py#L1710-L1718
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6421-L6451
func (s *Service) HypervisorUptime(id string) (string, error) {
	hypervisor, err := s.GetHypervisor(id)
	if err != nil {
		return "", err
	}
	if hypervisor.ServiceForcedDown {
		return "", ErrComputeServiceUnavailable
	}
	return "", ErrHypervisorUptimeUnsupported
}

func (h Hypervisor) identifiedBy(id string) bool {
	if strings.EqualFold(id, h.UUID) {
		return true
	}
	canonical, valid := integers.Parse(id)
	return valid && canonical == "1"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L1472-L1494
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L1519-L1593
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/stats.py#L70-L78
func (s *Service) hypervisor() Hypervisor {
	service := s.reportedService(computeServices[0])
	s.mu.RLock()
	defer s.mu.RUnlock()

	hypervisor := Hypervisor{
		ID:                HypervisorID,
		UUID:              HypervisorUUID,
		Hostname:          ComputeHost,
		Host:              ComputeHost,
		ServiceID:         HypervisorServiceID,
		ServiceUUID:       HypervisorServiceUUID,
		ServiceDisabled:   service.Disabled,
		DisabledReason:    service.DisabledReason,
		ServiceForcedDown: service.ForcedDown,
		Type:              fakeHypervisorType,
		Version:           fakeHypervisorVersion,
		HostIP:            hostIP,
		VCPUs:             fakeVCPUs,
		MemoryMiB:         fakeMemoryMiB,
		LocalGiB:          fakeLocalGiB,
		MemoryMiBUsed:     reservedHostMemoryMiB,
		Servers:           []HypervisorServer{},
	}
	records := slices.SortedFunc(maps.Values(s.servers), func(a, b *serverRecord) int {
		return cmp.Or(a.server.CreatedAt.Compare(b.server.CreatedAt), strings.Compare(a.server.ID, b.server.ID))
	})
	for _, record := range records {
		server := record.server
		if !server.Placed {
			continue
		}
		hypervisor.claim(server, server.Flavor.Flavor)
		if server.Resize != nil {
			hypervisor.claim(server, server.Resize.Flavor.Flavor)
		}
		hypervisor.RunningVMs++
		if server.TaskState != "" {
			hypervisor.CurrentWorkload++
		}
		hypervisor.Servers = append(hypervisor.Servers, HypervisorServer{ID: server.ID, Name: InstanceName(server)})
	}
	return hypervisor
}

func (h *Hypervisor) claim(server domain.Server, flavor domain.Flavor) {
	root := flavor.DiskGiB
	if server.BootVolume != nil {
		root = 0
	}
	h.VCPUsUsed += flavor.VCPUs
	h.MemoryMiBUsed += flavor.RAMMiB
	h.LocalGiBUsed += root + flavor.EphemeralGiB + flavor.SwapMiB/1024
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L779-L791
func likeSubstring(text, pattern string) bool {
	var expression strings.Builder
	expression.WriteString("(?is)^.*")
	escaped := false
	for _, char := range pattern {
		switch {
		case escaped:
			expression.WriteString(regexp.QuoteMeta(string(char)))
			escaped = false
		case char == '\\':
			escaped = true
		case char == '%':
			expression.WriteString(".*")
		case char == '_':
			expression.WriteString(".")
		default:
			expression.WriteString(regexp.QuoteMeta(string(char)))
		}
	}
	expression.WriteString(".*$")
	return regexp.MustCompile(expression.String()).MatchString(text)
}
