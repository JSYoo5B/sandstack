package baremetal

import (
	"cmp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// portgroupSchema is the schema of a port group.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/portgroup.py
var portgroupSchema = objectSchema{
	required: []string{"node_uuid"},
	properties: map[string]property{
		"address": nullableText, "extra": nullableObject, "mode": nullableText, "name": nullableText,
		"node_uuid": textField, "properties": nullableObject, "standalone_ports_supported": nullableBoolean,
		"uuid":             nullableText,
		"physical_network": {types: nullableText.types, maxLength: 64},
		"category":         {types: nullableText.types, maxLength: 80},
	},
}

var (
	portgroupPatchFields = []string{
		"address", "extra", "mode", "name", "node_uuid", "properties", "standalone_ports_supported",
		"physical_network", "category",
	}
	// portConnectionStates are those in which the wiring of a node may change.
	portConnectionStates = []string{
		domain.StateEnroll, domain.StateInspecting, domain.StateInspectWait, domain.StateManageable,
	}
	errMalformedURI = invalid("Malformed request URI.")
)

const defaultPortgroupMode = "active-backup"

var portgroupFieldVersions = map[string]int{
	"mode": 26, "properties": 26, "physical_network": 102, "category": 103, "dynamic_portgroup": 111,
}

// HidesPortgroupField reports whether a microversion does not show a field of
// one port group.
func HidesPortgroupField(minor int, field string) bool { return minor < portgroupFieldVersions[field] }

// RefusesPortgroupField reports whether a microversion refuses to select or
// sort by a field. Ironic lets the other new fields through.
func RefusesPortgroupField(minor int, field string) bool {
	return slices.Contains([]string{"mode", "properties", "dynamic_portgroup"}, field) &&
		HidesPortgroupField(minor, field)
}

func portgroupNotFound(ident string) error {
	return refuse(KindNotFound, "Portgroup %s could not be found.", ident)
}

func checkPortgroupBody(name string, body map[string]any) error {
	if err := portgroupSchema.check(name, body); err != nil {
		return err
	}
	if given := body["address"]; given != nil {
		address, ok := normalizeMAC(given)
		if !ok {
			return invalid("Expected valid MAC address for address: %s", pythonString(given))
		}
		body["address"] = address
	}
	return coerce(body, []string{"standalone_ports_supported"}, []string{"node_uuid", "uuid"})
}

func storePortgroup(group *domain.Portgroup, body map[string]any) {
	for field, target := range map[string]**string{
		"address": &group.Address, "name": &group.Name, "mode": &group.Mode, "category": &group.Category,
		"physical_network": &group.PhysicalNetwork,
	} {
		*target = textOf(body[field])
	}
	group.Extra = domain.CloneDocument(documentOf(body["extra"]))
	group.Properties = domain.CloneDocument(documentOf(body["properties"]))
	if supported, ok := body["standalone_ports_supported"].(bool); ok {
		group.StandalonePortsSupported = supported
	}
}

// PortgroupAttributes are the fields of the port group object.
func PortgroupAttributes(group domain.Portgroup) map[string]any {
	return map[string]any{
		"id": group.ID, "uuid": group.UUID, "created_at": timeText(&group.CreatedAt),
		"updated_at": timeText(group.UpdatedAt), "address": optional(group.Address), "extra": document(group.Extra),
		"internal_info": map[string]any{}, "mode": optional(group.Mode), "name": optional(group.Name),
		"properties": document(group.Properties), "standalone_ports_supported": group.StandalonePortsSupported,
		"node_uuid": group.NodeUUID, "physical_network": optional(group.PhysicalNetwork),
		"category": optional(group.Category), "dynamic_portgroup": false,
	}
}

// CreatePortgroup adds a port group to a node. Ironic refuses the paths below a
// node only after the policy.
func (s *Service) CreatePortgroup(caller Caller, body map[string]any, nested bool) (domain.Portgroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	body = domain.CloneDocument(body)
	if err := checkPortgroupBody("portgroup", body); err != nil {
		return domain.Portgroup{}, err
	}
	nodeUUID, _ := body["node_uuid"].(string)
	node := s.nodes[nodeUUID]
	target := ownership(nil, nil)
	if node != nil {
		target = ownership(node.Owner, node.Lessee)
	}
	if err := s.authorize(caller, "portgroup:create", target); err != nil {
		return domain.Portgroup{}, err
	}
	mode, _ := body["mode"].(string)
	name, _ := body["name"].(string)
	switch {
	case node == nil:
		return domain.Portgroup{}, invalid("Node %s could not be found.", nodeUUID)
	case nested:
		return domain.Portgroup{}, errMalformedURI
	case caller.Minor < 26 && (mode != "" || len(documentOf(body["properties"])) > 0):
		return domain.Portgroup{}, errNotAcceptable
	case name != "" && !IsLogicalName(name):
		return domain.Portgroup{}, invalid("Cannot create portgroup with invalid name '%s'", name)
	case mode == "":
		body["mode"] = defaultPortgroupMode
	}
	group := &domain.Portgroup{NodeUUID: node.UUID, CreatedAt: s.now(), StandalonePortsSupported: true}
	group.UUID, _ = body["uuid"].(string)
	if group.UUID == "" {
		group.UUID = s.newUUID()
	}
	storePortgroup(group, body)
	if err := s.checkUniquePortgroup(group); err != nil {
		return domain.Portgroup{}, err
	}
	group.ID = s.nextID()
	s.portgroups[group.UUID] = group
	return group.Clone(), nil
}

func (s *Service) checkUniquePortgroup(group *domain.Portgroup) error {
	for _, other := range s.portgroups {
		switch {
		case other.ID == group.ID:
		case group.Name != nil && equalText(group.Name, other.Name):
			return conflict("A portgroup with name %s already exists.", *group.Name)
		case group.Address != nil && equalText(group.Address, other.Address):
			return conflict("A portgroup with MAC address %s already exists.", *group.Address)
		case other.UUID == group.UUID:
			return conflict("A portgroup with UUID %s already exists.", group.UUID)
		}
	}
	return nil
}

func (s *Service) findPortgroup(ident string) *domain.Portgroup {
	if uuids.IsLike(ident) {
		return s.portgroups[ident]
	}
	address, isAddress := normalizeMAC(ident)
	for _, group := range s.portgroups {
		if isAddress && matchesText(&address, group.Address) || !isAddress && matchesText(&ident, group.Name) {
			return group
		}
	}
	return nil
}

func (s *Service) visiblePortgroup(
	caller Caller, ident, action string,
) (*domain.Portgroup, *domain.Node, error) {
	group := s.findPortgroup(ident)
	if group == nil && caller.JSONSuffix {
		ident += ".json"
		group = s.findPortgroup(ident)
	}
	if group == nil {
		return nil, nil, portgroupNotFound(ident)
	}
	node := s.nodes[group.NodeUUID]
	target := ownership(node.Owner, node.Lessee)
	if err := s.authorize(caller, "node:get", target); err != nil {
		if kindOf(err) == KindForbidden {
			return nil, nil, portgroupNotFound(ident)
		}
		return nil, nil, err
	}
	return group, node, s.authorize(caller, action, target)
}

// Portgroup returns one port group by its UUID, address or name.
func (s *Service) Portgroup(caller Caller, ident string, nested bool) (domain.Portgroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, _, err := s.visiblePortgroup(caller, ident, "portgroup:get")
	switch {
	case err != nil:
		return domain.Portgroup{}, err
	case nested:
		return domain.Portgroup{}, errMalformedURI
	}
	return group.Clone(), nil
}

// UpdatePortgroup applies a JSON Patch.
func (s *Service) UpdatePortgroup(caller Caller, ident string, body any, nested bool) (domain.Portgroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.Portgroup{}, err
	}
	group, node, err := s.visiblePortgroup(caller, ident, "portgroup:update")
	switch {
	case err != nil:
		return domain.Portgroup{}, err
	case nested:
		return domain.Portgroup{}, errMalformedURI
	case caller.Minor < 26 && (patch.reaches("/mode") || patch.reaches("/properties")):
		return domain.Portgroup{}, errNotAcceptable
	}
	if err := patch.checkFields(portgroupPatchFields); err != nil {
		return domain.Portgroup{}, err
	}
	for _, value := range patch.values("/name") {
		if name := pythonString(value); value != nil && name != "" && !IsLogicalName(name) {
			return domain.Portgroup{}, invalid("Portgroup %s: Cannot change name to invalid name '%s'", ident, name)
		}
	}
	target := node
	if requested := patch.values("/node_uuid"); len(requested) > 0 {
		if target, err = s.linkedNode(caller, node, requested[0]); err != nil {
			return domain.Portgroup{}, err
		}
	}
	patched, err := patch.apply(PortgroupAttributes(group.Clone()))
	if err != nil {
		return domain.Portgroup{}, err
	}
	patched["node_uuid"] = target.UUID
	if _, present := patched["mode"]; !present {
		return domain.Portgroup{}, invalid("'mode' is a mandatory attribute and can not be removed")
	}
	for field := range patched {
		if _, known := portgroupSchema.properties[field]; !known {
			delete(patched, field)
		}
	}
	if err := checkPortgroupBody("patch", patched); err != nil {
		return domain.Portgroup{}, err
	}
	if target.ProvisionState == domain.StateInspecting && caller.Minor >= 39 {
		return domain.Portgroup{}, conflict(
			`Cannot update portgroup "%s" on node "%s" while it is in state "inspecting".`, group.UUID, target.UUID)
	}
	if err := s.checkPortgroupMove(group, target); err != nil {
		return domain.Portgroup{}, err
	}
	updated := group.Clone()
	updated.NodeUUID = target.UUID
	storePortgroup(&updated, patched)
	if err := s.checkUniquePortgroup(&updated); err != nil {
		return domain.Portgroup{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*group = updated
	if patch.reaches("/physical_network") {
		s.wirePorts(group)
	}
	return group.Clone(), nil
}

// reaches reports whether an operation changes a field or something in it.
func (p patchDocument) reaches(path string) bool {
	return slices.ContainsFunc(p, func(operation patchOperation) bool {
		return operation.path == path || strings.HasPrefix(operation.path, path+"/")
	})
}

// linkedNode is the node that a patch moves a resource to. It must belong to
// the owner of the present one.
func (s *Service) linkedNode(caller Caller, present *domain.Node, requested any) (*domain.Node, error) {
	node, err := s.visibleNode(caller, pythonString(requested), "node:get")
	if err != nil || !equalText(node.Owner, present.Owner) {
		return nil, invalid("Unable to apply the requested node_uuid '%s'. Requested value was invalid.",
			pythonString(requested))
	}
	return node, nil
}

// checkPortgroupMove applies the rules of the conductor, which holds the lock
// of the node that the group will belong to.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func (s *Service) checkPortgroupMove(group *domain.Portgroup, node *domain.Node) error {
	if err := lock(node); err != nil {
		return err
	}
	switch {
	case group.NodeUUID == node.UUID:
	case !node.Maintenance && !slices.Contains(portConnectionStates, node.ProvisionState):
		return conflict("Portgroup %s can not be associated to node %s unless the node is in a %s state or in "+
			"maintenance mode. Current state is '%s'.",
			group.UUID, node.UUID, strings.Join(portConnectionStates, ", "), node.ProvisionState)
	case len(s.members(group)) > 0:
		return invalid("Portgroup %s can not be associated with node %s because there are ports associated with "+
			"this portgroup.", group.UUID, node.UUID)
	}
	return nil
}

func (s *Service) members(group *domain.Portgroup) []*domain.Port {
	return slices.DeleteFunc(s.portsByID(), func(port *domain.Port) bool { return port.PortgroupUUID != group.UUID })
}

// wirePorts gives the physical network of a group to its ports.
func (s *Service) wirePorts(group *domain.Portgroup) {
	now := s.now()
	for _, port := range s.members(group) {
		if !equalText(port.PhysicalNetwork, group.PhysicalNetwork) {
			port.PhysicalNetwork, port.UpdatedAt = group.PhysicalNetwork, &now
		}
	}
}

// DeletePortgroup removes a port group without ports.
func (s *Service) DeletePortgroup(caller Caller, ident string, nested bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, node, err := s.visiblePortgroup(caller, ident, "portgroup:delete")
	switch {
	case err != nil:
		return err
	case nested:
		return errMalformedURI
	}
	if err := lock(node); err != nil {
		return err
	}
	if len(s.members(group)) > 0 {
		return invalid("Cannot complete the requested action because portgroup %d contains ports.", group.ID)
	}
	delete(s.portgroups, group.UUID)
	return nil
}

// PortgroupFilter holds the query of a port group list.
type PortgroupFilter struct {
	ParentNode      string
	Node            string
	Address         *string
	Shards          []string
	ConductorGroups []string
}

// checkListParent checks the node or port group that a list is below. Ironic
// finds it by its UUID only and reports a missing node as a port group without
// a name.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py#L1987-L2057
func (s *Service) checkListParent(caller Caller, node, portgroup string) error {
	switch {
	case portgroup != "" && s.portgroups[portgroup] == nil:
		return portgroupNotFound(portgroup)
	case portgroup != "":
		_, _, err := s.visiblePortgroup(caller, portgroup, "node:get")
		return err
	case node != "" && s.nodes[node] == nil:
		return portgroupNotFound("None")
	case node != "":
		_, err := s.visibleNode(caller, node, "node:get")
		return err
	}
	return nil
}

// Portgroups lists the port groups whose node the caller may read.
func (s *Service) Portgroups(caller Caller, filter PortgroupFilter, page Page) ([]domain.Portgroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkListParent(caller, filter.ParentNode, ""); err != nil {
		return nil, err
	}
	filter.Node = cmp.Or(filter.ParentNode, filter.Node)
	project, err := s.listScope(caller, "portgroup", "")
	switch {
	case err != nil:
		return nil, err
	case filter.Shards != nil && caller.Minor < 106:
		return nil, notAllowed("Request not acceptable. The minimal required API version should be 1.106")
	case RefusesPortgroupField(caller.Minor, page.SortKey):
		return nil, errNotAcceptable
	}
	keys := []string{}
	for key := range PortgroupAttributes(domain.Portgroup{}) {
		keys = append(keys, key)
	}
	limit, err := page.validate([]string{"extra", "internal_info", "properties"}, keys)
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.portgroups[page.Marker] == nil {
		return nil, portgroupNotFound(page.Marker)
	}
	given := 0
	for _, used := range []bool{
		filter.Node != "", filter.Address != nil, len(filter.Shards) > 0, len(filter.ConductorGroups) > 0,
	} {
		if used {
			given++
		}
	}
	if given > 1 {
		return nil, invalid("Filtering by node, address, or shard simultaneously is not supported.")
	}
	if filter.Address != nil {
		// Ironic answers with the group itself rather than with a page.
		page.Marker = ""
	}
	nodeUUID := ""
	if filter.Node != "" {
		node := s.findNode(caller, filter.Node)
		if node == nil {
			return nil, nodeNotFound(filter.Node)
		}
		nodeUUID = node.UUID
	}
	var matched []*domain.Portgroup
	for _, group := range byID(s.portgroups, func(group *domain.Portgroup) int { return group.ID }) {
		node := s.nodes[group.NodeUUID]
		visible := project == "" || matchesText(&project, node.Owner) || matchesText(&project, node.Lessee)
		if group.UUID == page.Marker ||
			visible && (nodeUUID == "" || node.UUID == nodeUUID) && matchesText(filter.Address, group.Address) &&
				(len(filter.Shards) == 0 || node.Shard != nil && slices.Contains(filter.Shards, *node.Shard)) &&
				(len(filter.ConductorGroups) == 0 || slices.Contains(filter.ConductorGroups, node.ConductorGroup)) {
			matched = append(matched, group)
		}
	}
	matched = paginate(matched, page, limit,
		func(group *domain.Portgroup) string { return group.UUID },
		func(group *domain.Portgroup) any { return PortgroupAttributes(*group)[page.SortKey] })
	groups := make([]domain.Portgroup, len(matched))
	for i, group := range matched {
		groups[i] = group.Clone()
	}
	return groups, nil
}

// portgroupFor is the port group that a port names. It must be on the same
// node.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/port.py
func (s *Service) portgroupFor(requested any, node *domain.Node) (*domain.Portgroup, error) {
	if requested == nil || requested == "" {
		return nil, nil
	}
	uuid := pythonString(requested)
	group := s.portgroups[uuid]
	switch {
	case group == nil:
		return nil, invalid("Portgroup %s could not be found.", uuid)
	case group.NodeUUID != node.UUID:
		return nil, invalid("Invalid portgroup %s.", uuid)
	}
	return group, nil
}

// joinPortgroup keeps the ports of a group in one physical network. The first
// port gives its network to a group without one.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/utils.py
func (s *Service) joinPortgroup(port *domain.Port, group *domain.Portgroup) error {
	others := slices.DeleteFunc(s.members(group), func(other *domain.Port) bool { return other.ID == port.ID })
	network := group.PhysicalNetwork
	switch {
	case len(others) > 0:
		network = others[0].PhysicalNetwork
	case network == nil:
		group.PhysicalNetwork = port.PhysicalNetwork
		return nil
	}
	if !equalText(port.PhysicalNetwork, network) {
		return conflict("Port with physical network %s cannot become a member of port group %s which has ports in "+
			"physical network %s.", pythonString(optional(port.PhysicalNetwork)), group.UUID,
			pythonString(optional(network)))
	}
	return nil
}
