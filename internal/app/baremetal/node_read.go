package baremetal

import (
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// Node returns one node.
func (s *Service) Node(caller Caller, ident string) (NodeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNodeWithSuffix(caller, ident, "node:get")
	if err != nil {
		return NodeView{}, err
	}
	return s.view(caller, node), nil
}

// NodeStates returns a node for its states subresource.
func (s *Service) NodeStates(caller Caller, ident string) (NodeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:get_states")
	if err != nil {
		return NodeView{}, err
	}
	return NodeView{Node: node.Clone()}, nil
}

// NodeFilter holds the query of a node list. A nil member filters nothing.
type NodeFilter struct {
	ChassisUUID         *string
	InstanceUUID        *string
	InstanceName        *string
	Associated          *bool
	Maintenance         *bool
	Retired             *bool
	Sharded             *bool
	IncludeChildren     *bool
	ProvisionState      *string
	Driver              *string
	ResourceClass       *string
	Fault               *string
	ConductorGroup      *string
	Conductor           *string
	Owner               *string
	Lessee              *string
	Project             *string
	DescriptionContains *string
	ParentNode          *string
	Shards              []string
	Fields              []string
}

var (
	unsortableNodeFields = []string{
		"properties", "driver_info", "extra", "instance_info", "driver_internal_info", "clean_step",
		"deploy_step", "raid_config", "target_raid_config", "traits", "network_data", "service_step",
	}
	sortableNodeFields = slices.Sorted(maps.Keys(NodeAttributes(domain.Node{})))
	knownFaults        = []string{"power failure", "clean failure", "rescue abort failure", "service failure"}
)

func matchesText(filter, value *string) bool {
	return filter == nil || value != nil && *filter == *value
}

func matchesFlag(filter *bool, value bool) bool { return filter == nil || *filter == value }

// checkNodeFilter refuses what a microversion does not know.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
func checkNodeFilter(caller Caller, filter NodeFilter, sortKey string) error {
	if filter.Fields != nil && caller.Minor < 8 {
		return errNotAcceptable
	}
	hidden := hiddenNodeFields(caller.Minor)
	for _, field := range hidden {
		if slices.Contains(filter.Fields, field) || sortKey == field {
			return errNotAcceptable
		}
	}
	if state := filter.ProvisionState; state != nil {
		if caller.Minor < 9 {
			return errNotAcceptable
		}
		if !domain.KnownState(*state) {
			return invalid(`Provision state "%s" is not valid`, *state)
		}
	}
	for _, gate := range []struct {
		given bool
		minor int
	}{
		{filter.Driver != nil, 16}, {filter.ResourceClass != nil, 21}, {filter.Fault != nil, 42},
		{filter.ConductorGroup != nil, 46}, {filter.Conductor != nil, 49}, {filter.Owner != nil, 50},
		{filter.Lessee != nil, 65}, {filter.Shards != nil || filter.Sharded != nil, 82},
		{filter.ParentNode != nil || filter.IncludeChildren != nil, 83},
	} {
		if gate.given && caller.Minor < gate.minor {
			return notAllowed("Request not acceptable. The minimal required API version should be 1.%d", gate.minor)
		}
	}
	if filter.InstanceName != nil && caller.Minor < 104 {
		return notAllowed("instance_name is not acceptable in this API version")
	}
	if filter.Fault != nil && !slices.Contains(knownFaults, *filter.Fault) {
		return invalid(`Unrecognized fault "%s" is specified, allowed faults are ('%s')`,
			*filter.Fault, strings.Join(knownFaults, "', '"))
	}
	return nil
}

// Nodes lists the nodes that the caller may read.
func (s *Service) Nodes(caller Caller, filter NodeFilter, page Page) ([]NodeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	requested := ""
	if filter.Project != nil {
		requested = *filter.Project
	}
	project, err := s.listScope(caller, "node", requested)
	if err != nil {
		return nil, err
	}
	if err := checkNodeFilter(caller, filter, page.SortKey); err != nil {
		return nil, err
	}
	limit, err := page.validate(unsortableNodeFields, sortableNodeFields)
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.nodes[page.Marker] == nil {
		return nil, nodeNotFound(page.Marker)
	}
	if filter.ChassisUUID != nil {
		if _, err := s.findChassis(*filter.ChassisUUID); err != nil {
			return nil, err
		}
	}
	var matched []*domain.Node
	for _, node := range s.nodesByID() {
		owned := matchesText(&project, node.Owner) || matchesText(&project, node.Lessee)
		if node.UUID == page.Marker || (project == "" || owned) && filter.matches(node) {
			matched = append(matched, node)
		}
	}
	matched = paginate(matched, page, limit,
		func(node *domain.Node) string { return node.UUID },
		func(node *domain.Node) any { return NodeAttributes(*node)[page.SortKey] })
	views := make([]NodeView, len(matched))
	for i, node := range matched {
		views[i] = s.view(caller, node)
	}
	return views, nil
}

func (f NodeFilter) matches(node *domain.Node) bool {
	children := f.IncludeChildren != nil && *f.IncludeChildren
	if !children && (f.ParentNode == nil && node.ParentNode != nil || !matchesText(f.ParentNode, node.ParentNode)) {
		return false
	}
	if f.Shards != nil && (node.Shard == nil || !slices.Contains(f.Shards, *node.Shard)) {
		return false
	}
	if f.DescriptionContains != nil && (node.Description == nil || !strings.Contains(
		strings.ToLower(*node.Description), strings.ToLower(*f.DescriptionContains))) {
		return false
	}
	host := ConductorHost
	return matchesText(f.InstanceUUID, node.InstanceUUID) && matchesText(f.InstanceName, node.InstanceName) &&
		matchesFlag(f.Associated, node.InstanceUUID != nil) && matchesFlag(f.Sharded, node.Shard != nil) &&
		matchesFlag(f.Maintenance, node.Maintenance) && matchesFlag(f.Retired, node.Retired) &&
		matchesText(f.ProvisionState, &node.ProvisionState) && matchesText(f.Driver, &node.Driver) &&
		matchesText(f.ResourceClass, node.ResourceClass) && matchesText(f.Fault, &node.Fault) &&
		matchesText(f.ConductorGroup, &node.ConductorGroup) && matchesText(f.Conductor, &host) &&
		matchesText(f.Owner, node.Owner) && matchesText(f.ChassisUUID, node.ChassisUUID) &&
		matchesText(f.Lessee, node.Lessee)
}
