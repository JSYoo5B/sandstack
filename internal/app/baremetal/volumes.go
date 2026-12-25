package baremetal

import (
	"cmp"
	"maps"
	"math"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// VolumeKind is what tells volume connectors and volume targets apart.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/volume_connector.py
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/volume_target.py
type VolumeKind struct {
	// Name is "connector" or "target".
	Name string
	// Defaults are the members of a list without details.
	Defaults []string

	schema      objectSchema
	patchFields []string
	unsortable  []string
	// taken reports the conflict of two volumes, if any.
	taken func(volume, other *domain.Volume) string
}

var volumeFields = map[string]property{
	"uuid": nullableText, "node_uuid": textField, "extra": nullableObject,
}

// VolumeConnectors identify a node to a storage network.
var VolumeConnectors = VolumeKind{
	Name:     "connector",
	Defaults: []string{"uuid", "node_uuid", "type", "connector_id"},
	schema: withFields(objectSchema{
		properties: volumeFields, required: []string{"connector_id", "node_uuid", "type"},
	}, map[string]property{"connector_id": textField, "type": textField}),
	patchFields: []string{"connector_id", "extra", "node_uuid", "type"},
	unsortable:  []string{"extra"},
	taken: func(volume, other *domain.Volume) string {
		kind, id := volume.Attributes["type"], volume.Attributes["connector_id"]
		if kind != other.Attributes["type"] || id != other.Attributes["connector_id"] {
			return ""
		}
		return "A volume connector with type " + pythonString(kind) + " and connector ID " + pythonString(id) +
			" already exists."
	},
}

// VolumeTargets are the remote volumes that a node uses.
var VolumeTargets = VolumeKind{
	Name:     "target",
	Defaults: []string{"uuid", "node_uuid", "volume_type", "boot_index", "volume_id"},
	schema: withFields(objectSchema{
		properties: volumeFields, required: []string{"boot_index", "node_uuid", "volume_id", "volume_type"},
	}, map[string]property{
		"boot_index": {types: []string{"integer"}}, "properties": nullableObject,
		"volume_id": textField, "volume_type": textField,
	}),
	patchFields: []string{"boot_index", "extra", "node_uuid", "properties", "volume_id", "volume_type"},
	unsortable:  []string{"extra", "properties"},
	taken: func(volume, other *domain.Volume) string {
		index := volume.Attributes["boot_index"]
		if volume.NodeUUID != other.NodeUUID || index != other.Attributes["boot_index"] {
			return ""
		}
		return "A volume target with boot index '" + Repr(index) + "' for the same node already exists."
	},
}

func (k VolumeKind) notFound(uuid string) error {
	return refuse(KindNotFound, "Volume %s %s could not be found.", k.Name, uuid)
}

// VolumeAttributes are the fields of a volume object, without its secrets.
func VolumeAttributes(volume domain.Volume) map[string]any {
	view := map[string]any{
		"id": volume.ID, "uuid": volume.UUID, "node_uuid": volume.NodeUUID,
		"created_at": timeText(&volume.CreatedAt), "updated_at": timeText(volume.UpdatedAt),
	}
	maps.Copy(view, volume.Attributes)
	if properties, ok := view["properties"].(map[string]any); ok {
		view["properties"] = maskDocument(properties)
	}
	return view
}

func (k VolumeKind) check(name string, body map[string]any) error {
	if err := k.schema.check(name, body); err != nil {
		return err
	}
	return coerce(body, nil, []string{"node_uuid", "uuid"})
}

// attributes are the stored members of a checked body.
func (k VolumeKind) attributes(body map[string]any) (map[string]any, error) {
	stored := map[string]any{}
	for field := range k.schema.properties {
		value := body[field]
		switch field {
		case "uuid", "node_uuid":
			continue
		case "extra", "properties":
			value = domain.CloneDocument(document(documentOf(value)))
		case "boot_index":
			index, ok := parseInteger(value)
			if !ok || !index.IsInt64() || index.Int64() > math.MaxInt32 || index.Int64() < math.MinInt32 {
				return nil, invalid("Boot index %s is out of range.", pythonString(value))
			}
			value = int(index.Int64())
		}
		stored[field] = value
	}
	return stored, nil
}

func (s *Service) checkUniqueVolume(kind VolumeKind, volume *domain.Volume) error {
	for _, other := range s.volumes[kind.Name] {
		if other.ID == volume.ID {
			continue
		}
		if reason := kind.taken(volume, other); reason != "" {
			return conflict("%s", reason)
		}
		if other.UUID == volume.UUID {
			return conflict("A volume %s with UUID %s already exists.", kind.Name, volume.UUID)
		}
	}
	return nil
}

// CheckVolumes enforces the rule of the links to the volumes. Ironic checks it
// without a node, so an owner does not pass it.
func (s *Service) CheckVolumes(caller Caller) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authorize(caller, "volume:get", nil)
}

// CreateVolume adds a volume to a node, whatever the node is doing.
func (s *Service) CreateVolume(
	caller Caller, kind VolumeKind, body map[string]any, nested bool,
) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := kind.check(kind.Name, body); err != nil {
		return domain.Volume{}, err
	}
	nodeUUID, _ := body["node_uuid"].(string)
	node := s.nodes[nodeUUID]
	target := ownership(nil, nil)
	if node != nil {
		target = ownership(node.Owner, node.Lessee)
	}
	if err := s.authorize(caller, "volume:create", target); err != nil {
		return domain.Volume{}, err
	}
	switch {
	case node == nil:
		return domain.Volume{}, invalid("Invalid input for field/attribute node_uuid. Value: '%s'. ", nodeUUID)
	case nested:
		return domain.Volume{}, errMalformedURI
	}
	attributes, err := kind.attributes(body)
	if err != nil {
		return domain.Volume{}, err
	}
	volume := &domain.Volume{NodeUUID: node.UUID, CreatedAt: s.now(), Attributes: attributes}
	volume.UUID, _ = body["uuid"].(string)
	if volume.UUID == "" {
		volume.UUID = s.newUUID()
	}
	if err := s.checkUniqueVolume(kind, volume); err != nil {
		return domain.Volume{}, err
	}
	volume.ID = s.nextID()
	s.volumes[kind.Name][volume.UUID] = volume
	return volume.Clone(), nil
}

func (s *Service) visibleVolume(
	caller Caller, kind VolumeKind, uuid, action string,
) (*domain.Volume, *domain.Node, error) {
	volume := s.volumes[kind.Name][uuid]
	if volume == nil {
		return nil, nil, kind.notFound(uuid)
	}
	node := s.nodes[volume.NodeUUID]
	target := ownership(node.Owner, node.Lessee)
	if err := s.authorize(caller, "node:get", target); err != nil {
		if kindOf(err) == KindForbidden {
			return nil, nil, kind.notFound(uuid)
		}
		return nil, nil, err
	}
	return volume, node, s.authorize(caller, action, target)
}

// redactTarget hides the properties of a target from a caller that is not an
// administrator or a reader of the whole system.
func (s *Service) redactTarget(caller Caller, volume domain.Volume) domain.Volume {
	if _, ok := volume.Attributes["properties"]; ok && !s.allows(caller, "volume:view_target_properties", nil) {
		volume.Attributes["properties"] = map[string]any{
			"redacted_contents": "** Value redacted: Requires permission baremetal:volume:view_target_properties " +
				"access. Permission denied. **",
		}
	}
	return volume
}

// Volume returns one volume.
func (s *Service) Volume(caller Caller, kind VolumeKind, uuid string, nested bool) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, _, err := s.visibleVolume(caller, kind, uuid, "volume:get")
	switch {
	case err != nil:
		return domain.Volume{}, err
	case nested:
		return domain.Volume{}, errMalformedURI
	}
	return s.redactTarget(caller, volume.Clone()), nil
}

// UpdateVolume applies a JSON Patch while the power of the node is off.
func (s *Service) UpdateVolume(
	caller Caller, kind VolumeKind, uuid string, body any, nested bool,
) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.Volume{}, err
	}
	volume, node, err := s.visibleVolume(caller, kind, uuid, "volume:update")
	switch {
	case err != nil:
		return domain.Volume{}, err
	case nested:
		return domain.Volume{}, errMalformedURI
	}
	if err := patch.checkFields(kind.patchFields); err != nil {
		return domain.Volume{}, err
	}
	requested := patch.values("/node_uuid")
	for _, value := range requested {
		if given, _ := value.(string); !uuids.IsLike(given) {
			return domain.Volume{}, invalid("Expected a UUID for node_uuid, but received %s.", pythonString(value))
		}
	}
	if len(requested) > 0 {
		if node, err = s.linkedNode(caller, node, requested[0]); err != nil {
			return domain.Volume{}, err
		}
	}
	current := domain.CloneDocument(volume.Attributes)
	current["uuid"], current["node_uuid"] = volume.UUID, nil
	patched, err := patch.hiding("properties").apply(current)
	if err != nil {
		return domain.Volume{}, err
	}
	patched["node_uuid"] = node.UUID
	if index, ok := patched["boot_index"].(int); ok {
		patched["boot_index"] = numberOf(index)
	}
	if err := kind.check("patch", patched); err != nil {
		return domain.Volume{}, err
	}
	attributes, err := kind.attributes(patched)
	if err != nil {
		return domain.Volume{}, err
	}
	if err := lock(node); err != nil {
		return domain.Volume{}, err
	}
	if node.PowerState != domain.PowerOff {
		return domain.Volume{}, invalidState("volume "+kind.Name+" update", node, powerText(node))
	}
	updated := volume.Clone()
	updated.NodeUUID, updated.Attributes = node.UUID, attributes
	if err := s.checkUniqueVolume(kind, &updated); err != nil {
		return domain.Volume{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*volume = updated
	return s.redactTarget(caller, volume.Clone()), nil
}

func powerText(node *domain.Node) string { return cmp.Or(node.PowerState, "None") }

// DeleteVolume removes a volume. A node that is in use must be off.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py#L2528-L2607
func (s *Service) DeleteVolume(caller Caller, kind VolumeKind, uuid string, nested bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, node, err := s.visibleVolume(caller, kind, uuid, "volume:delete")
	switch {
	case err != nil:
		return err
	case nested:
		return errMalformedURI
	}
	if err := lock(node); err != nil {
		return err
	}
	// Only the removal of a node counts an available node among those states.
	removable := node.ProvisionState != domain.StateAvailable &&
		slices.Contains(domain.DeleteAllowedStates, node.ProvisionState)
	if !removable && node.PowerState != domain.PowerOff {
		return invalidState("volume "+kind.Name+" deletion", node, powerText(node))
	}
	delete(s.volumes[kind.Name], uuid)
	return nil
}

// Volumes lists the volumes of the nodes that the caller may read. A list below
// a node takes the UUID of the node, and the filter also takes its name.
func (s *Service) Volumes(
	caller Caller, kind VolumeKind, parent, filter string, page Page,
) ([]domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if parent != "" {
		if s.nodes[parent] == nil {
			return nil, nodeNotFound(parent)
		}
		if _, err := s.visibleNode(caller, parent, "node:get"); err != nil {
			return nil, err
		}
	}
	project, err := s.listScope(caller, "volume", "")
	if err != nil {
		return nil, err
	}
	keys := []string{"id", "created_at", "updated_at"}
	limit, err := page.validate(kind.unsortable, append(keys, slices.Collect(maps.Keys(kind.schema.properties))...))
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.volumes[kind.Name][page.Marker] == nil {
		return nil, kind.notFound(page.Marker)
	}
	nodeUUID := ""
	if ident := cmp.Or(parent, filter); ident != "" {
		node := s.findNode(caller, ident)
		if node == nil {
			return nil, nodeNotFound(ident)
		}
		nodeUUID = node.UUID
	}
	stored := byID(s.volumes[kind.Name], func(volume *domain.Volume) int { return volume.ID })
	matched := slices.DeleteFunc(stored, func(volume *domain.Volume) bool {
		node := s.nodes[volume.NodeUUID]
		visible := project == "" || matchesText(&project, node.Owner) || matchesText(&project, node.Lessee)
		return volume.UUID != page.Marker && (!visible || nodeUUID != "" && node.UUID != nodeUUID)
	})
	matched = paginate(matched, page, limit,
		func(volume *domain.Volume) string { return volume.UUID },
		func(volume *domain.Volume) any { return VolumeAttributes(*volume)[page.SortKey] })
	volumes := make([]domain.Volume, len(matched))
	for i, volume := range matched {
		volumes[i] = s.redactTarget(caller, volume.Clone())
	}
	return volumes, nil
}

// removeVolumes drops the volumes of a node that is removed.
func (s *Service) removeVolumes(node *domain.Node) {
	for _, volumes := range s.volumes {
		maps.DeleteFunc(volumes, func(_ string, volume *domain.Volume) bool { return volume.NodeUUID == node.UUID })
	}
}
