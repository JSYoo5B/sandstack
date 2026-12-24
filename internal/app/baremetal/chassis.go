package baremetal

import (
	"cmp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// chassisSchema is the schema of a chassis.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/chassis.py
var chassisSchema = objectSchema{properties: map[string]property{
	"uuid": nullableText, "extra": nullableObject,
	"description": {types: nullableText.types, maxLength: 255},
}}

func checkChassisBody(name string, body map[string]any) error {
	if err := chassisSchema.check(name, body); err != nil {
		return err
	}
	return coerce(body, nil, []string{"uuid"})
}

func (s *Service) findChassis(uuid string) (*domain.Chassis, error) {
	if chassis := s.chassis[uuid]; chassis != nil {
		return chassis, nil
	}
	return nil, refuse(KindNotFound, "Chassis %s could not be found.", uuid)
}

// ChassisAttributes are the fields of the chassis object.
func ChassisAttributes(chassis domain.Chassis) map[string]any {
	return map[string]any{
		"id": chassis.ID, "uuid": chassis.UUID, "created_at": timeText(&chassis.CreatedAt),
		"updated_at": timeText(chassis.UpdatedAt), "description": optional(chassis.Description),
		"extra": document(chassis.Extra),
	}
}

// CreateChassis adds a chassis.
func (s *Service) CreateChassis(caller Caller, body map[string]any) (domain.Chassis, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := checkChassisBody("chassis", body); err != nil {
		return domain.Chassis{}, err
	}
	if err := s.authorize(caller, "chassis:create", nil); err != nil {
		return domain.Chassis{}, err
	}
	chassis := &domain.Chassis{
		CreatedAt: s.now(), Description: textOf(body["description"]),
		Extra: domain.CloneDocument(documentOf(body["extra"])),
	}
	chassis.UUID, _ = body["uuid"].(string)
	if chassis.UUID == "" {
		chassis.UUID = s.newUUID()
	}
	if s.chassis[chassis.UUID] != nil {
		return domain.Chassis{}, conflict("A chassis with UUID %s already exists.", chassis.UUID)
	}
	chassis.ID = s.nextID()
	s.chassis[chassis.UUID] = chassis
	return chassis.Clone(), nil
}

// Chassis returns one chassis.
func (s *Service) Chassis(caller Caller, uuid string) (domain.Chassis, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "chassis:get", nil); err != nil {
		return domain.Chassis{}, err
	}
	chassis, err := s.findChassis(uuid)
	if err != nil {
		return domain.Chassis{}, err
	}
	return chassis.Clone(), nil
}

// AllChassis lists every chassis.
func (s *Service) AllChassis(caller Caller, page Page) ([]domain.Chassis, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "chassis:get", nil); err != nil {
		return nil, err
	}
	limit, err := page.validate([]string{"extra"}, []string{"id", "uuid", "created_at", "updated_at", "description"})
	if err != nil {
		return nil, err
	}
	if page.Marker != "" {
		if _, err := s.findChassis(page.Marker); err != nil {
			return nil, err
		}
	}
	stored := byID(s.chassis, func(chassis *domain.Chassis) int { return chassis.ID })
	stored = paginate(stored, page, limit,
		func(chassis *domain.Chassis) string { return chassis.UUID },
		func(chassis *domain.Chassis) any { return ChassisAttributes(*chassis)[page.SortKey] })
	listed := make([]domain.Chassis, len(stored))
	for i, chassis := range stored {
		listed[i] = chassis.Clone()
	}
	return listed, nil
}

// UpdateChassis applies a JSON Patch.
func (s *Service) UpdateChassis(caller Caller, uuid string, body any) (domain.Chassis, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.Chassis{}, err
	}
	if err := s.authorize(caller, "chassis:update", nil); err != nil {
		return domain.Chassis{}, err
	}
	if err := patch.checkFields([]string{"uuid", "extra", "description"}); err != nil {
		return domain.Chassis{}, err
	}
	chassis, err := s.findChassis(uuid)
	if err != nil {
		return domain.Chassis{}, err
	}
	patched, err := patch.apply(ChassisAttributes(chassis.Clone()))
	if err != nil {
		return domain.Chassis{}, err
	}
	for _, field := range []string{"id", "created_at", "updated_at"} {
		delete(patched, field)
	}
	if err := checkChassisBody("patch", patched); err != nil {
		return domain.Chassis{}, err
	}
	if patched["uuid"] != chassis.UUID {
		return domain.Chassis{}, invalid("Cannot overwrite UUID for an existing Chassis.")
	}
	now := s.now()
	chassis.UpdatedAt = &now
	chassis.Description, chassis.Extra = textOf(patched["description"]), documentOf(patched["extra"])
	return chassis.Clone(), nil
}

// DeleteChassis removes a chassis that holds no node.
func (s *Service) DeleteChassis(caller Caller, uuid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "chassis:delete", nil); err != nil {
		return err
	}
	chassis, err := s.findChassis(uuid)
	if err != nil {
		return err
	}
	for _, node := range s.nodes {
		if matchesText(&uuid, node.ChassisUUID) {
			return invalid("Cannot complete the requested action because chassis %s contains nodes.", chassis.UUID)
		}
	}
	delete(s.chassis, uuid)
	return nil
}

// Children lists the UUIDs of the nodes below a node, after that of the node.
func (s *Service) Children(caller Caller, ident string) (parent string, children []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:get")
	if err != nil {
		return "", nil, err
	}
	project, err := s.listScope(caller, "node", "")
	if err != nil {
		return "", nil, err
	}
	children = []string{}
	for _, child := range s.nodesByID() {
		visible := project == "" || matchesText(&project, child.Owner) || matchesText(&project, child.Lessee)
		if visible && matchesText(&node.UUID, child.ParentNode) {
			children = append(children, child.UUID)
		}
	}
	return node.UUID, children, nil
}

// Shard is a group of nodes. The nodes outside any shard are named "None".
type Shard struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Shards counts the nodes of each shard, the largest first.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/db/sqlalchemy/api.py
func (s *Service) Shards(caller Caller) ([]Shard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "shards:get", nil); err != nil {
		return nil, err
	}
	shards := []Shard{}
	nodes := s.nodesByID()
	slices.SortStableFunc(nodes, func(a, b *domain.Node) int {
		return compareValues(optional(a.Shard), optional(b.Shard))
	})
	for i, node := range nodes {
		if i == 0 || !equalText(node.Shard, nodes[i-1].Shard) {
			shards = append(shards, Shard{Name: pythonString(optional(node.Shard))})
		}
		shards[len(shards)-1].Count++
	}
	slices.SortStableFunc(shards, func(a, b Shard) int { return cmp.Compare(b.Count, a.Count) })
	return shards, nil
}
