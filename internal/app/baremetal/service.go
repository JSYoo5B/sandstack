// Package baremetal implements the operations of the emulated Bare Metal
// service. SandStack stands in for the hardware, so nothing here reaches a
// management controller or an image.
package baremetal

import (
	"cmp"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	// DriverName is the only enabled hardware type.
	DriverName = "fake-hardware"
	// ConductorHost is the only conductor, which holds the locks.
	ConductorHost = "sandstack"
	// MaximumLimit is the largest page.
	MaximumLimit = 1000
)

// Service keeps the bare metal state in memory.
type Service struct {
	mu          sync.Mutex
	policy      *policy.Enforcer
	now         func() time.Time
	newUUID     func() string
	randomIndex func(int) int

	startedAt   time.Time
	hold        bool
	sequence    int
	nodes       map[string]*domain.Node
	ports       map[string]*domain.Port
	allocations map[string]*domain.Allocation
	portgroups  map[string]*domain.Portgroup
	chassis     map[string]*domain.Chassis
	history     map[string][]domain.Event

	// volumes are kept by the name of their kind and then by UUID.
	volumes         map[string]map[string]*domain.Volume
	templates       map[string]*domain.DeployTemplate
	runbooks        map[string]*domain.Runbook
	inspectionRules map[string]*domain.InspectionRule
}

// New returns a service without any node.
func New(now func() time.Time, newUUID func() string, randomIndex func(int) int) (*Service, error) {
	enforcer, err := newPolicy()
	if err != nil {
		return nil, err
	}
	service := &Service{policy: enforcer, now: now, newUUID: newUUID, randomIndex: randomIndex}
	service.Reset()
	return service, nil
}

// Reset removes every resource and stops holding operations.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.startedAt = s.now()
	s.hold = false
	s.sequence = 0
	s.nodes = map[string]*domain.Node{}
	s.ports = map[string]*domain.Port{}
	s.allocations = map[string]*domain.Allocation{}
	s.portgroups = map[string]*domain.Portgroup{}
	s.chassis = map[string]*domain.Chassis{}
	s.history = map[string][]domain.Event{}
	s.volumes = map[string]map[string]*domain.Volume{VolumeConnectors.Name: {}, VolumeTargets.Name: {}}
	s.templates = map[string]*domain.DeployTemplate{}
	s.runbooks = map[string]*domain.Runbook{}
	s.inspectionRules = map[string]*domain.InspectionRule{}
}

func (s *Service) nextID() int {
	s.sequence++
	return s.sequence
}

var (
	logicalName  = regexp.MustCompile(`^(?i)[A-Z0-9\-._~]+$`)
	hostnameSafe = regexp.MustCompile(`^[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?(\.[a-z0-9\-_]{0,62}[a-z0-9])*\.?$`)
)

// IsLogicalName reports whether a value has the form of a resource name.
func IsLogicalName(value string) bool {
	return len([]rune(value)) <= 255 && logicalName.MatchString(value)
}

func (s *Service) findNode(caller Caller, ident string) *domain.Node {
	if uuids.IsLike(ident) {
		return s.nodes[ident]
	}
	if caller.Minor < 5 {
		return nil
	}
	return s.nodeNamed(ident)
}

func (s *Service) nodeNamed(name string) *domain.Node {
	for _, node := range s.nodes {
		if node.Name != nil && *node.Name == name {
			return node
		}
	}
	return nil
}

// visibleNode finds a node and hides one that the caller cannot read, then
// enforces the rule of the operation.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
func (s *Service) visibleNode(caller Caller, ident, action string) (*domain.Node, error) {
	node := s.findNode(caller, ident)
	if node == nil {
		return nil, nodeNotFound(ident)
	}
	return node, s.authorizeNode(caller, node, ident, action)
}

func (s *Service) visibleNodeWithSuffix(caller Caller, ident, action string) (*domain.Node, error) {
	node := s.findNode(caller, ident)
	if node == nil && caller.JSONSuffix {
		ident += ".json"
		node = s.findNode(caller, ident)
	}
	if node == nil {
		return nil, nodeNotFound(ident)
	}
	return node, s.authorizeNode(caller, node, ident, action)
}

func (s *Service) authorizeNode(caller Caller, node *domain.Node, ident, action string) error {
	target := ownership(node.Owner, node.Lessee)
	if err := s.authorize(caller, "node:get", target); err != nil {
		if kindOf(err) == KindForbidden {
			return nodeNotFound(ident)
		}
		return err
	}
	return s.authorize(caller, action, target)
}

// lock refuses work on a node that an operation holds.
func lock(node *domain.Node) error {
	if node.Reservation == "" {
		return nil
	}
	return conflict("Node %s is locked by host %s, please retry after the current operation is completed.",
		node.UUID, node.Reservation)
}

func (s *Service) touch(node *domain.Node) {
	now := s.now()
	node.UpdatedAt = &now
}

// listScope returns the project that a listing is limited to, or "" for all.
func (s *Service) listScope(caller Caller, kind, requested string) (string, error) {
	listAll := s.authorize(caller, kind+":list_all", nil)
	if listAll == nil {
		return requested, nil
	}
	project := caller.project()
	if project == "" || (requested != "" && requested != project) {
		return "", listAll
	}
	return project, s.authorize(caller, kind+":list", nil)
}

func byID[T any](items map[string]*T, id func(*T) int) []*T {
	sorted := make([]*T, 0, len(items))
	for _, item := range items {
		sorted = append(sorted, item)
	}
	slices.SortFunc(sorted, func(a, b *T) int { return cmp.Compare(id(a), id(b)) })
	return sorted
}

func (s *Service) nodesByID() []*domain.Node {
	return byID(s.nodes, func(node *domain.Node) int { return node.ID })
}

func (s *Service) portsByID() []*domain.Port {
	return byID(s.ports, func(port *domain.Port) int { return port.ID })
}

func (s *Service) allocationsByID() []*domain.Allocation {
	return byID(s.allocations, func(allocation *domain.Allocation) int { return allocation.ID })
}

// Started is when the conductor registered itself.
func (s *Service) Started() any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return timeText(&s.startedAt)
}
