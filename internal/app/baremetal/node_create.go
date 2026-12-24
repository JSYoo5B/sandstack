package baremetal

import (
	"math/big"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var reservedNodeNames = []string{"maintenance", "management", "states", "vendor_passthru", "detail", "validate"}

// NodeView is a node as one caller may read it.
type NodeView struct {
	domain.Node
}

func (s *Service) view(caller Caller, node *domain.Node) NodeView {
	return NodeView{Node: s.sanitize(caller, node)}
}

// CreateNode enrolls a node. The body is validated ahead of the policy, as the
// decorators of Ironic's controller do.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) CreateNode(caller Caller, body map[string]any) (NodeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	body = domain.CloneDocument(body)
	if err := checkNodeBody(nodeSchema, "node", body); err != nil {
		return NodeView{}, err
	}
	selfOwned := s.allows(caller, "node:create:self_owned_node", nil)
	if !selfOwned {
		if err := s.authorize(caller, "node:create", nil); err != nil {
			return NodeView{}, err
		}
	}
	for _, field := range hiddenNodeFields(caller.Minor) {
		if value := body[field]; value != nil && (field != "conductor_group" || value != "") {
			return NodeView{}, errNotAcceptable
		}
	}
	if name := body["name"]; name != nil {
		if err := checkNodeName(caller, name, "Cannot create node with invalid name '%s'"); err != nil {
			return NodeView{}, err
		}
	}
	if !caller.system() && selfOwned {
		if owner, _ := body["owner"].(string); owner != "" && owner != caller.project() {
			return NodeView{}, invalid("Cannot create a node as a project scoped admin with an owner " +
				"other than your own project.")
		}
		body["owner"] = orNull(caller.project())
	}
	if err := s.checkNodeLinks(caller, body); err != nil {
		return NodeView{}, err
	}

	node := &domain.Node{
		UUID: s.newUUID(), CreatedAt: s.now(), ProvisionState: domain.StateEnroll, Internal: map[string]any{},
	}
	if uuid, _ := body["uuid"].(string); uuid != "" {
		node.UUID = uuid
	}
	if caller.Minor < 11 {
		node.ProvisionState = domain.StateAvailable
	}
	store(node, body)
	if node.ResourceClass != nil && *node.ResourceClass == "" {
		node.ResourceClass = nil
	}
	if err := checkConductor(node); err != nil {
		return NodeView{}, err
	}
	if err := chooseInterfaces(node); err != nil {
		return NodeView{}, err
	}
	if err := checkProperties(node); err != nil {
		return NodeView{}, err
	}
	if err := s.checkUniqueNode(node); err != nil {
		return NodeView{}, err
	}
	node.ID = s.nextID()
	s.nodes[node.UUID] = node
	return s.view(caller, node), nil
}

func checkNodeName(caller Caller, value any, message string) error {
	if caller.Minor < 5 {
		return errNotAcceptable
	}
	name, ok := value.(string)
	valid := ok && len([]rune(name)) <= 255 && !uuids.IsLike(name)
	if caller.Minor < 10 {
		valid = valid && hostnameSafe.MatchString(name)
	} else {
		valid = valid && IsLogicalName(name)
	}
	if !valid {
		return invalid(message, pythonString(value))
	}
	if slices.Contains(reservedNodeNames, name) {
		return invalid(`The word "%s" is reserved and can not be used as a node name. Reserved words are: %s.`,
			name, strings.Join(reservedNodeNames, ", "))
	}
	return nil
}

// checkNodeLinks refuses any chassis, which SandStack does not serve, and a
// parent that the caller cannot read or that another project owns.
func (s *Service) checkNodeLinks(caller Caller, body map[string]any) error {
	if chassis, _ := body["chassis_uuid"].(string); chassis != "" {
		return invalid("Chassis %s could not be found.", chassis)
	}
	parent, _ := body["parent_node"].(string)
	if parent == "" {
		return nil
	}
	node, err := s.visibleNode(caller, parent, "node:get")
	if err != nil || optional(node.Owner) != body["owner"] {
		return invalid("Unable to apply the requested parent_node '%s'. Requested value was invalid.", parent)
	}
	body["parent_node"] = node.UUID
	return nil
}

func checkConductor(node *domain.Node) error {
	if node.Driver == DriverName && node.ConductorGroup == "" {
		return nil
	}
	return invalid("No valid host was found. Reason: No conductor service registered which supports driver %s "+
		`for conductor group "%s". Ensure the driver is valid and enabled.`, node.Driver, node.ConductorGroup)
}

// chooseInterfaces fills in the defaults and refuses an interface that is not
// enabled. A value in instance_info is checked without being stored.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/driver_factory.py
func chooseInterfaces(node *domain.Node) error {
	for _, kind := range InterfaceTypes {
		enabled := EnabledInterface(kind)
		requested, _ := node.InstanceInfo[kind+"_interface"].(string)
		for _, name := range []string{requested, node.Interfaces[kind]} {
			if name != "" && name != enabled {
				return invalid("Could not find the following interface in the 'ironic.hardware.interfaces.%s' "+
					"entrypoint: %s. Valid interfaces are ['%s'].", kind, name, enabled)
			}
		}
		if requested == "" && node.Interfaces[kind] == "" {
			node.Interfaces[kind] = enabled
		}
	}
	return nil
}

// checkProperties refuses sizes that are not non-negative integers.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/objects/node.py
func checkProperties(node *domain.Node) error {
	var refused []string
	for _, name := range []string{"local_gb", "memory_mb"} {
		value := node.Properties[name]
		if value == nil {
			continue
		}
		if number, ok := parseInteger(value); !ok || number.Cmp(new(big.Int)) < 0 {
			refused = append(refused, name+"="+pythonString(value))
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return invalid("The following properties for node %s should be non-negative integers, "+
		"but provided values are: %s", node.UUID, strings.Join(refused, ", "))
}

func (s *Service) checkUniqueNode(node *domain.Node) error {
	if stored := s.nodes[node.UUID]; stored != nil && stored != node && stored.ID != node.ID {
		return conflict("A node with UUID %s already exists.", node.UUID)
	}
	for _, other := range s.nodes {
		if other.ID == node.ID {
			continue
		}
		if node.Name != nil && other.Name != nil && *node.Name == *other.Name {
			return conflict("A node with name %s already exists.", *node.Name)
		}
		if node.InstanceUUID != nil && other.InstanceUUID != nil && *node.InstanceUUID == *other.InstanceUUID {
			return conflict("Instance %s is already associated with a node, it cannot be associated with this "+
				"other node %s", *node.InstanceUUID, node.UUID)
		}
	}
	return nil
}
