package baremetal

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// portSchema is the schema of a port.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/port.py
var portSchema = objectSchema{
	required: []string{"address"},
	between:  oneNodeNamed,
	properties: map[string]property{
		"address": textField, "extra": nullableObject, "is_smartnic": nullableBoolean,
		"local_link_connection": nullableObject, "node_ident": textField, "node_uuid": textField,
		"physical_network": {types: nullableText.types, maxLength: 64}, "portgroup_uuid": nullableText,
		"pxe_enabled": nullableBoolean, "uuid": nullableText, "name": nullableText,
		"description":                     {types: nullableText.types, maxLength: 255},
		"vendor":                          {types: nullableText.types, maxLength: 32},
		"category":                        {types: nullableText.types, maxLength: 80},
		"available_for_dynamic_portgroup": booleanField,
	},
}

func oneNodeNamed(body map[string]any) string {
	_, byIdent := body["node_ident"]
	_, byUUID := body["node_uuid"]
	switch {
	case byIdent && byUUID:
		return Repr(body) + " is valid under each of {'required': ['node_uuid']}, {'required': ['node_ident']}"
	case !byIdent && !byUUID:
		return Repr(body) + " is not valid under any of the given schemas. Possible root cause: " +
			"'node_ident' is a required property"
	}
	return ""
}

var portPatchFields = []string{
	"address", "extra", "is_smartnic", "local_link_connection", "node_ident", "node_uuid",
	"physical_network", "portgroup_uuid", "pxe_enabled", "name", "description", "vendor", "category",
	"available_for_dynamic_portgroup",
}

var portFieldVersions = map[string]int{
	"internal_info": 18, "pxe_enabled": 19, "local_link_connection": 19, "portgroup_uuid": 24,
	"physical_network": 34, "is_smartnic": 53, "name": 88, "description": 97, "vendor": 100, "category": 101,
	"available_for_dynamic_portgroup": 111,
}

// HidesPortField reports whether a microversion does not know a port field.
func HidesPortField(minor int, field string) bool { return minor < portFieldVersions[field] }

// CheckPortFields refuses fields that a microversion does not know.
func CheckPortFields(caller Caller, fields []string) error {
	for _, field := range fields {
		if field != "internal_info" && HidesPortField(caller.Minor, field) {
			return errNotAcceptable
		}
	}
	return nil
}

// checkLinkFields refuses parts of local_link_connection that a microversion
// does not know. OVN switches were accepted between 1.90 and 1.104.
func checkLinkFields(caller Caller, link map[string]any) error {
	_, typed := link["network_type"]
	_, virtual := link["vtep-logical-switch"]
	if typed && caller.Minor < 64 || virtual && !AllowsOVNSwitches(caller.Minor) {
		return errNotAcceptable
	}
	return nil
}

// AllowsOVNSwitches reports whether a microversion shows OVN switch names.
func AllowsOVNSwitches(minor int) bool { return minor >= 90 && minor < 105 }

// checkPortBody validates a body and normalizes its addresses.
func checkPortBody(name string, body map[string]any) error {
	if err := portSchema.check(name, body); err != nil {
		return err
	}
	address, ok := normalizeMAC(body["address"])
	if !ok {
		return invalid("Expected valid MAC address for address: %s", pythonString(body["address"]))
	}
	body["address"] = address
	identifiers := []string{"node_uuid", "portgroup_uuid", "uuid"}
	if err := coerce(body, []string{"is_smartnic", "pxe_enabled"}, identifiers); err != nil {
		return err
	}
	return checkLocalLink(documentOf(body["local_link_connection"]))
}

// checkLocalLink accepts the switch descriptions of Ironic and normalizes the
// switch address.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
func checkLocalLink(link map[string]any) error {
	if len(link) == 0 {
		return nil
	}
	schema := objectSchema{properties: map[string]property{
		"port_id": textField, "switch_id": textField, "hostname": textField, "switch_info": textField,
		"network_type":        {types: []string{"string"}, enum: []string{"managed", "unmanaged"}},
		"vtep-logical-switch": textField, "vtep-physical-switch": textField,
	}}
	has := func(names ...string) bool {
		return !slices.ContainsFunc(names, func(name string) bool { _, ok := link[name]; return !ok })
	}
	described := has("port_id", "switch_id") || has("port_id", "hostname") ||
		has("port_id", "vtep-logical-switch", "vtep-physical-switch") || link["network_type"] == "unmanaged"
	pairedSwitches := has("vtep-logical-switch") == has("vtep-physical-switch")
	if schema.refusal(link) != "" || !described || !pairedSwitches {
		return invalid("Schema error for local_link_connection: %s is not valid under any of the given schemas. "+
			"Possible root cause: %s", Repr(link), localLinkCause(schema, link))
	}
	given, present := link["switch_id"].(string)
	if !present {
		return nil
	}
	if address, ok := normalizeMAC(given); ok {
		link["switch_id"] = address
		return nil
	}
	if lowered := strings.ToLower(given); datapathID.MatchString(lowered) {
		link["switch_id"] = lowered
		return nil
	}
	return invalid("Expected a MAC address or OpenFlow datapath ID but received %s.", given)
}

func localLinkCause(schema objectSchema, link map[string]any) string {
	missing := func(names ...string) string {
		for _, name := range names {
			if _, ok := link[name]; !ok {
				return fmt.Sprintf("'%s' is a required property", name)
			}
		}
		return ""
	}
	unknown := maps.Clone(link)
	maps.DeleteFunc(unknown, func(name string, _ any) bool {
		_, known := schema.properties[name]
		return known
	})
	if len(unknown) > 0 {
		return objectSchema{properties: schema.properties}.refusal(unknown)
	}
	_, logical := link["vtep-logical-switch"]
	_, physical := link["vtep-physical-switch"]
	switch {
	case logical && !physical:
		return "'vtep-physical-switch' is a dependency of 'vtep-logical-switch'"
	case physical && !logical:
		return "'vtep-logical-switch' is a dependency of 'vtep-physical-switch'"
	}
	return cmp.Or(
		missing("port_id", "switch_id"),
		missing("port_id", "hostname"),
		missing("network_type"),
		missing("port_id", "vtep-logical-switch", "vtep-physical-switch"),
		(objectSchema{}).refusal(link),
	)
}

func storePort(port *domain.Port, body map[string]any) {
	port.Address, _ = body["address"].(string)
	port.Extra = domain.CloneDocument(documentOf(body["extra"]))
	port.LocalLinkConnection = domain.CloneDocument(documentOf(body["local_link_connection"]))
	for field, target := range map[string]**string{
		"name": &port.Name, "description": &port.Description, "vendor": &port.Vendor,
		"category": &port.Category, "physical_network": &port.PhysicalNetwork,
	} {
		*target = textOf(body[field])
	}
	for field, target := range map[string]*bool{
		"pxe_enabled": &port.PXEEnabled, "is_smartnic": &port.SmartNIC,
		"available_for_dynamic_portgroup": &port.AvailableForDynamicPortgroup,
	} {
		if value, ok := body[field].(bool); ok {
			*target = value
		}
	}
}

func portBodyFields(body map[string]any) []string {
	var fields []string
	for field := range body {
		fields = append(fields, field)
	}
	return fields
}

// CreatePort adds a port to a node.
func (s *Service) CreatePort(caller Caller, body map[string]any) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	body = domain.CloneDocument(body)
	if err := checkPortBody("port", body); err != nil {
		return domain.Port{}, err
	}
	ident, _ := body["node_uuid"].(string)
	if named, _ := body["node_ident"].(string); named != "" {
		if caller.Minor < 94 {
			return domain.Port{}, errNotAcceptable
		}
		ident = named
	}
	node := s.findNode(caller, ident)
	target := ownership(nil, nil)
	if node != nil {
		target = ownership(node.Owner, node.Lessee)
	}
	if err := s.authorize(caller, "port:create", target); err != nil {
		return domain.Port{}, err
	}
	if node == nil {
		return domain.Port{}, invalid("Node %s could not be found.", pythonString(body["node_uuid"]))
	}
	if err := CheckPortFields(caller, portBodyFields(body)); err != nil {
		return domain.Port{}, err
	}
	if err := checkLinkFields(caller, documentOf(body["local_link_connection"])); err != nil {
		return domain.Port{}, err
	}
	group, err := s.portgroupFor(body["portgroup_uuid"], node)
	if err != nil {
		return domain.Port{}, err
	}
	if err := checkPortDetails(body); err != nil {
		return domain.Port{}, err
	}
	if group != nil && !group.StandalonePortsSupported && body["pxe_enabled"] == true {
		return domain.Port{}, conflict("Port group %s doesn't support standalone ports. This port cannot be created "+
			"as a member of that portgroup as the port's 'pxe_enabled' field was set to True.", group.UUID)
	}
	port := &domain.Port{
		UUID: s.newUUID(), NodeUUID: node.UUID, CreatedAt: s.now(),
		PXEEnabled: true, AvailableForDynamicPortgroup: true,
	}
	if uuid, _ := body["uuid"].(string); uuid != "" {
		port.UUID = uuid
	}
	storePort(port, body)
	if group != nil {
		port.PortgroupUUID = group.UUID
		if err := s.joinPortgroup(port, group); err != nil {
			return domain.Port{}, err
		}
	}
	if err := s.checkUniquePort(port); err != nil {
		return domain.Port{}, err
	}
	port.ID = s.nextID()
	s.ports[port.UUID] = port
	return port.Clone(), nil
}

func checkPortDetails(body map[string]any) error {
	link := documentOf(body["local_link_connection"])
	_, hasPort := link["port_id"]
	_, hasHost := link["hostname"]
	if body["is_smartnic"] == true && (!hasPort || !hasHost) {
		return invalid("Smart NIC port must have port_id and hostname in local_link_connection")
	}
	if body["physical_network"] == "" {
		return invalid("A non-empty value is required when setting physical_network")
	}
	return nil
}

func (s *Service) checkUniquePort(port *domain.Port) error {
	for _, other := range s.ports {
		switch {
		case other.ID == port.ID:
		case other.Address == port.Address:
			return conflict("A port with MAC address %s already exists.", port.Address)
		case port.Name != nil && other.Name != nil && *port.Name == *other.Name:
			return conflict("A port with name %s already exists.", *port.Name)
		case other.UUID == port.UUID:
			return conflict("A port with UUID %s already exists.", port.UUID)
		}
	}
	return nil
}

func (s *Service) visiblePort(caller Caller, ident, action string) (*domain.Port, *domain.Node, error) {
	missing := refuse(KindNotFound, "Port %s could not be found.", ident)
	port := s.ports[ident]
	for _, candidate := range s.ports {
		if port != nil || uuids.IsLike(ident) {
			break
		}
		address, isAddress := normalizeMAC(ident)
		if isAddress && candidate.Address == address || matchesText(&ident, candidate.Name) {
			port = candidate
		}
	}
	if port == nil {
		return nil, nil, missing
	}
	node := s.nodes[port.NodeUUID]
	target := ownership(node.Owner, node.Lessee)
	if err := s.authorize(caller, "node:get", target); err != nil {
		if kindOf(err) == KindForbidden {
			return nil, nil, missing
		}
		return nil, nil, err
	}
	return port, node, s.authorize(caller, action, target)
}

// Port returns one port by its UUID, address or name.
func (s *Service) Port(caller Caller, ident string) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, _, err := s.visiblePort(caller, ident, "port:get")
	if err != nil {
		return domain.Port{}, err
	}
	return port.Clone(), nil
}

// PortAttributes are the fields of the port object.
func PortAttributes(port domain.Port) map[string]any {
	return map[string]any{
		"id": port.ID, "uuid": port.UUID, "created_at": timeText(&port.CreatedAt),
		"updated_at": timeText(port.UpdatedAt), "address": port.Address, "extra": document(port.Extra),
		"internal_info": map[string]any{}, "is_smartnic": port.SmartNIC,
		"local_link_connection": document(port.LocalLinkConnection), "node_uuid": port.NodeUUID,
		"physical_network": optional(port.PhysicalNetwork), "pxe_enabled": port.PXEEnabled,
		"name": optional(port.Name), "description": optional(port.Description), "vendor": optional(port.Vendor),
		"category": optional(port.Category), "portgroup_uuid": orNull(port.PortgroupUUID),
		"available_for_dynamic_portgroup": port.AvailableForDynamicPortgroup,
	}
}

// UpdatePort applies a JSON Patch.
func (s *Service) UpdatePort(caller Caller, ident string, body any) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.Port{}, err
	}
	if err := patch.checkFields(portPatchFields); err != nil {
		return domain.Port{}, err
	}
	for _, field := range []string{
		"pxe_enabled", "local_link_connection", "portgroup_uuid", "physical_network", "is_smartnic",
	} {
		if (patch.touches("/"+field) || patch.removes("/"+field)) && HidesPortField(caller.Minor, field) {
			return domain.Port{}, errNotAcceptable
		}
	}
	const linkType = "/local_link_connection/network_type"
	if caller.Minor < 64 && (patch.touches(linkType) || patch.removes(linkType)) {
		return domain.Port{}, errNotAcceptable
	}
	port, node, err := s.visiblePort(caller, ident, "port:update")
	if err != nil {
		return domain.Port{}, err
	}
	target := node
	if nodes := patch.values("/node_uuid"); len(nodes) > 0 {
		requested := pythonString(nodes[0])
		target, err = s.visibleNode(caller, requested, "node:get")
		if err != nil || !equalText(target.Owner, node.Owner) {
			return domain.Port{}, invalid("Unable to apply the requested node_uuid '%s'. Requested value was invalid.",
				requested)
		}
	}
	patched, err := patch.apply(PortAttributes(port.Clone()))
	if err != nil {
		return domain.Port{}, err
	}
	patched["node_uuid"] = target.UUID
	group, err := s.portgroupFor(patched["portgroup_uuid"], target)
	if err != nil {
		return domain.Port{}, err
	}
	for field := range patched {
		if _, known := portSchema.properties[field]; !known {
			delete(patched, field)
		}
	}
	if err := checkPortBody("patch", patched); err != nil {
		return domain.Port{}, err
	}
	if node.ProvisionState == domain.StateInspecting && caller.Minor >= 39 {
		return domain.Port{}, conflict(`Cannot update port "%s" on "%s" while it is in state "inspecting".`,
			port.UUID, node.UUID)
	}
	if err := checkPortDetails(patched); err != nil {
		return domain.Port{}, err
	}
	if group != nil && caller.Minor >= 102 && patch.reaches("/physical_network") {
		return domain.Port{}, invalid("physical_network cannot be changed while the port belongs to a portgroup.")
	}
	updated := port.Clone()
	updated.NodeUUID, updated.PortgroupUUID = target.UUID, ""
	if group != nil {
		updated.PortgroupUUID = group.UUID
	}
	storePort(&updated, patched)
	if err := checkPortUpdate(target, port, &updated); err != nil {
		return domain.Port{}, err
	}
	if group != nil && (port.PortgroupUUID != group.UUID || !equalText(port.PhysicalNetwork, updated.PhysicalNetwork)) {
		if err := s.joinPortgroup(&updated, group); err != nil {
			return domain.Port{}, err
		}
	}
	if err := s.checkUniquePort(&updated); err != nil {
		return domain.Port{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*port = updated
	return port.Clone(), nil
}

// checkPortUpdate keeps an in-use address and connectivity.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func checkPortUpdate(node *domain.Node, stored, updated *domain.Port) error {
	if err := lock(node); err != nil {
		return err
	}
	if node.Maintenance {
		return nil
	}
	inUse := node.ProvisionState == domain.StateActive || node.InstanceUUID != nil
	if inUse && stored.Address != updated.Address {
		return conflict("Cannot update hardware address for port %s as node %s is active or has instance UUID "+
			"assigned", stored.UUID, node.UUID)
	}
	moved := stored.PXEEnabled != updated.PXEEnabled || stored.PortgroupUUID != updated.PortgroupUUID ||
		!reflect.DeepEqual(document(stored.LocalLinkConnection), document(updated.LocalLinkConnection)) ||
		!equalText(stored.PhysicalNetwork, updated.PhysicalNetwork)
	if moved && !slices.Contains(portConnectionStates, node.ProvisionState) {
		return conflict("Port %s can not have any connectivity attributes (portgroup_id, pxe_enabled, "+
			"local_link_connection, physical_network) updated unless node %s is in a %s state or in maintenance "+
			"mode. The current state is %s.",
			stored.UUID, node.UUID, strings.Join(portConnectionStates, ", "), node.ProvisionState)
	}
	return nil
}

// DeletePort removes a port by its UUID.
func (s *Service) DeletePort(caller Caller, uuid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, node, err := s.visiblePort(caller, uuid, "port:delete")
	if err != nil {
		return err
	}
	if err := lock(node); err != nil {
		return err
	}
	delete(s.ports, port.UUID)
	return nil
}

// PortFilter holds the query of a port list.
type PortFilter struct {
	ParentNode          string
	ParentPortgroup     string
	Node                string
	Portgroup           string
	Address             *string
	Shards              []string
	DescriptionContains *string
	ConductorGroups     []string
}

// Ports lists the ports whose node the caller may read.
func (s *Service) Ports(caller Caller, filter PortFilter, page Page) ([]domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkListParent(caller, filter.ParentNode, filter.ParentPortgroup); err != nil {
		return nil, err
	}
	filter.Node = cmp.Or(filter.ParentNode, filter.Node)
	filter.Portgroup = cmp.Or(filter.ParentPortgroup, filter.Portgroup)
	project, err := s.listScope(caller, "port", "")
	if err != nil {
		return nil, err
	}
	if err := CheckPortFields(caller, []string{page.SortKey}); err != nil {
		return nil, err
	}
	switch {
	case filter.Portgroup != "" && caller.Minor < 24, filter.Node != "" && caller.Minor < 5 && !uuids.IsLike(filter.Node):
		return nil, errNotAcceptable
	case filter.Shards != nil && caller.Minor < 82:
		return nil, notAllowed("Request not acceptable. The minimal required API version should be 1.82")
	}
	keys := []string{}
	for key := range PortAttributes(domain.Port{}) {
		keys = append(keys, key)
	}
	limit, err := page.validate([]string{"extra", "internal_info", "local_link_connection"}, keys)
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.ports[page.Marker] == nil {
		return nil, refuse(KindNotFound, "Port %s could not be found.", page.Marker)
	}
	given := 0
	for _, used := range []bool{filter.Node != "", filter.Portgroup != "", len(filter.Shards) > 0} {
		if used {
			given++
		}
	}
	switch {
	case given > 1:
		return nil, refuse(KindForbidden, "Operation not permitted.")
	case len(filter.ConductorGroups) > 0 && (filter.Node != "" || filter.Portgroup != "" || filter.Address != nil):
		return nil, invalid("Filtering by conductor_groups cannot be combined with node_ident, portgroup_ident, " +
			"or node address filters.")
	}
	groupUUID := ""
	if filter.Portgroup != "" {
		group := s.findPortgroup(filter.Portgroup)
		if group == nil {
			return nil, portgroupNotFound(filter.Portgroup)
		}
		groupUUID = group.UUID
	}
	nodeUUID := ""
	if filter.Node != "" {
		node := s.findNode(caller, filter.Node)
		if node == nil {
			return nil, nodeNotFound(filter.Node)
		}
		nodeUUID = node.UUID
	}
	var matched []*domain.Port
	for _, port := range s.portsByID() {
		node := s.nodes[port.NodeUUID]
		visible := project == "" || matchesText(&project, node.Owner) || matchesText(&project, node.Lessee)
		if port.UUID == page.Marker || visible && (nodeUUID == "" || node.UUID == nodeUUID) &&
			(groupUUID == "" || port.PortgroupUUID == groupUUID) && filter.matches(node, port) {
			matched = append(matched, port)
		}
	}
	matched = paginate(matched, page, limit,
		func(port *domain.Port) string { return port.UUID },
		func(port *domain.Port) any { return PortAttributes(*port)[page.SortKey] })
	ports := make([]domain.Port, len(matched))
	for i, port := range matched {
		ports[i] = port.Clone()
	}
	return ports, nil
}

func (f PortFilter) matches(node *domain.Node, port *domain.Port) bool {
	return matchesText(f.Address, &port.Address) &&
		(len(f.Shards) == 0 || node.Shard != nil && slices.Contains(f.Shards, *node.Shard)) &&
		(len(f.ConductorGroups) == 0 || slices.Contains(f.ConductorGroups, node.ConductorGroup)) &&
		(f.DescriptionContains == nil || port.Description != nil &&
			strings.Contains(strings.ToLower(*port.Description), strings.ToLower(*f.DescriptionContains)))
}
