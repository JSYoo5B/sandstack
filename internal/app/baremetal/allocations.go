package baremetal

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var candidateName = regexp.MustCompile(`(?i)^[A-Z0-9-._~]{1,255}$`)

func candidateRefusal(value any) string {
	name, ok := value.(string)
	cause := " is not of type 'string'"
	switch {
	case ok && (uuids.IsLike(name) || candidateName.MatchString(name)):
		return ""
	case ok:
		cause = " is not a 'uuid'"
	}
	return Repr(value) + " is not valid under any of the given schemas. Possible root cause: " + Repr(value) + cause
}

var allocationOperation = objectSchema{
	required: []string{"op", "path"},
	properties: map[string]property{
		"op":    {enum: []string{"add", "replace", "remove"}},
		"path":  textField,
		"value": {types: []string{"string", "object", "null", "integer", "boolean"}},
	},
}

func checkAllocationPatch(body any) error {
	items, ok := body.([]any)
	if !ok {
		return invalid("Schema error: %s is not of type 'array'", Repr(body))
	}
	for _, item := range items {
		if message := allocationOperation.refusal(item); message != "" {
			return invalid("Schema error: %s", message)
		}
	}
	return nil
}

func allocationSchema(minor int) objectSchema {
	texts := property{types: []string{"array", "null"}, check: func(value any) string {
		items, _ := value.([]any)
		for _, item := range slices.Backward(items) {
			if message := candidateRefusal(item); message != "" {
				return message
			}
		}
		return ""
	}}
	schema := objectSchema{properties: map[string]property{
		"candidate_nodes": texts, "extra": nullableObject, "name": nullableText, "owner": nullableText,
		"resource_class": {types: nullableText.types, maxLength: 80}, "uuid": nullableText,
		"traits": {types: []string{"array", "null"}, check: refuseTraits},
	}}
	if minor >= 58 {
		schema.properties["node"] = nullableText
	}
	return schema
}

func checkAllocationBody(caller Caller, body map[string]any) error {
	if message := allocationSchema(caller.Minor).firstRefusal(body,
		"candidate_nodes", "extra", "name", "owner", "resource_class", "traits", "uuid", "node"); message != "" {
		return invalid("Schema error: %s", message)
	}
	if uuid, ok := body["uuid"].(string); ok && uuid != "" && !uuids.IsLike(uuid) {
		return invalid("Schema error: %s is not a 'uuid'", Repr(uuid))
	}
	return nil
}

// CreateAllocation reserves a node. The answer shows the allocation before the
// conductor has chosen the node.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/allocation.py
func (s *Service) CreateAllocation(caller Caller, body map[string]any) (domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	body = domain.CloneDocument(body)
	if err := checkAllocationBody(caller, body); err != nil {
		return domain.Allocation{}, err
	}
	if err := s.authorizeAllocation(caller, body); err != nil {
		return domain.Allocation{}, err
	}
	allocation := &domain.Allocation{
		CreatedAt: s.now(), Name: textOf(body["name"]), Owner: textOf(body["owner"]),
		ResourceClass: textOf(body["resource_class"]), Traits: textList(body["traits"]),
		Extra: documentOf(body["extra"]), State: domain.AllocationAllocating,
	}
	backfilled, err := s.backfilledNode(caller, body)
	if err != nil {
		return domain.Allocation{}, err
	}
	if !hasText(allocation.ResourceClass) {
		if backfilled == nil {
			return domain.Allocation{}, invalid("The resource_class field is mandatory when not backfilling")
		}
		allocation.ResourceClass = backfilled.ResourceClass
	}
	allocation.CandidateNodes, err = s.candidateNodes(caller, textList(body["candidate_nodes"]))
	if err != nil {
		return domain.Allocation{}, err
	}
	allocation.UUID, _ = body["uuid"].(string)
	if allocation.UUID == "" {
		allocation.UUID = s.newUUID()
		if backfilled != nil && backfilled.InstanceUUID != nil {
			allocation.UUID = *backfilled.InstanceUUID
		}
	}
	if err := s.checkUniqueAllocation(allocation); err != nil {
		return domain.Allocation{}, err
	}
	allocation.ID = s.nextID()
	s.allocations[allocation.UUID] = allocation
	created := allocation.Clone()
	if backfilled != nil {
		if err := s.backfill(allocation, backfilled); err != nil {
			return domain.Allocation{}, err
		}
		return allocation.Clone(), nil
	}
	s.allocate(allocation)
	return created, nil
}

func (s *Service) authorizeAllocation(caller Caller, body map[string]any) error {
	owner, _ := body["owner"].(string)
	restricted := s.authorize(caller, "allocation:create_restricted", nil)
	if err := s.authorize(caller, "allocation:create", nil); err != nil {
		if kindOf(err) != KindForbidden || caller.project() != "" && owner != "" && caller.project() != owner {
			return err
		}
		if restricted != nil {
			return restricted
		}
		body["owner"] = orNull(caller.project())
	}
	if _, given := body["owner"]; given && caller.Minor < 60 {
		return errNotAcceptable
	}
	if name, _ := body["name"].(string); name != "" && !IsLogicalName(name) {
		return invalid("Cannot create allocation with invalid name '%s'", name)
	}
	switch {
	case caller.system():
	case owner == "":
		body["owner"] = orNull(caller.project())
	case restricted != nil && owner != caller.project():
		return refuse(KindForbidden, "Cannot create allocation with an owner Project ID value %s not matching the "+
			"requester Project ID %s. Policy baremetal:allocation:create_restricted is required for this capability.",
			owner, caller.project())
	}
	return nil
}

func (s *Service) backfilledNode(caller Caller, body map[string]any) (*domain.Node, error) {
	ident, _ := body["node"].(string)
	if ident == "" {
		return nil, nil
	}
	node, err := s.visibleNode(caller, ident, "node:get")
	if err != nil {
		if kindOf(err) == KindNotFound {
			return nil, invalid("%s", err)
		}
		return nil, err
	}
	return node, nil
}

func (s *Service) candidateNodes(caller Caller, idents []string) ([]string, error) {
	project := caller.project()
	if s.allows(caller, "allocation:create_restricted", nil) {
		project = ""
	}
	var found, missing []string
	for _, ident := range idents {
		node := s.nodes[ident]
		if node == nil {
			node = s.nodeNamed(ident)
		}
		if node == nil ||
			project != "" && !matchesText(&project, node.Owner) && !matchesText(&project, node.Lessee) {
			missing = append(missing, ident)
			continue
		}
		found = append(found, node.UUID)
	}
	if len(missing) > 0 {
		return nil, invalid("Nodes cannot be found: %s", strings.Join(missing, ", "))
	}
	return found, nil
}

func (s *Service) checkUniqueAllocation(allocation *domain.Allocation) error {
	for _, other := range s.allocations {
		if other.ID == allocation.ID {
			continue
		}
		if allocation.Name != nil && other.Name != nil && *allocation.Name == *other.Name {
			return conflict("An allocation with name %s already exists.", *allocation.Name)
		}
		if other.UUID == allocation.UUID {
			return conflict("An allocation with UUID %s already exists.", allocation.UUID)
		}
	}
	return nil
}

// allocate chooses a node, as the conductor does after the answer. A node of
// the same name goes first and the rest are taken at random.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/allocations.py
func (s *Service) allocate(allocation *domain.Allocation) {
	class := pythonString(optional(allocation.ResourceClass))
	var nodes []*domain.Node
	for _, node := range s.nodesByID() {
		if s.isAllocatable(node, allocation) {
			nodes = append(nodes, node)
		}
	}
	if len(nodes) == 0 {
		reason := "no available nodes match the resource class " + class
		if len(allocation.CandidateNodes) > 0 {
			reason = "none of the requested nodes are available and match the resource class " + class
		}
		s.failAllocation(allocation, reason)
		return
	}
	nodes = slices.DeleteFunc(nodes, func(node *domain.Node) bool {
		return len(missingTraits(node, allocation.Traits)) > 0
	})
	if len(nodes) == 0 {
		s.failAllocation(allocation, "no suitable nodes have the requested traits "+
			strings.Join(allocation.Traits, ", "))
		return
	}
	suitable := len(nodes)
	nodes = slices.DeleteFunc(nodes, func(node *domain.Node) bool { return node.Reservation != "" })
	if len(nodes) == 0 {
		s.failAllocation(allocation, "could not reserve any of "+Repr(suitable)+" suitable nodes")
		return
	}
	chosen := nodes[s.randomIndex(len(nodes))]
	for _, node := range nodes {
		if allocation.Name != nil && matchesText(allocation.Name, node.Name) {
			chosen = node
		}
	}
	if err := s.checkInstanceFree(allocation.UUID, chosen); err != nil {
		s.failAllocation(allocation, "")
		allocation.LastError = "Unexpected exception during allocation: " + err.Error()
		return
	}
	s.reserve(allocation, chosen)
}

// checkInstanceFree refuses an allocation whose UUID is the instance of another
// node, since the allocation becomes the instance of its node.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/db/sqlalchemy/api.py
func (s *Service) checkInstanceFree(instance string, node *domain.Node) error {
	for _, other := range s.nodes {
		if other != node && matchesText(&instance, other.InstanceUUID) {
			return conflict("Instance %s is already associated with a node, it cannot be associated with this "+
				"other node %s", instance, node.UUID)
		}
	}
	return nil
}

func (s *Service) isAllocatable(node *domain.Node, allocation *domain.Allocation) bool {
	owned := !hasText(allocation.Owner) || matchesText(allocation.Owner, node.Owner) ||
		matchesText(allocation.Owner, node.Lessee)
	candidate := len(allocation.CandidateNodes) == 0 || slices.Contains(allocation.CandidateNodes, node.UUID)
	return owned && candidate && equalText(allocation.ResourceClass, node.ResourceClass) &&
		node.ProvisionState == domain.StateAvailable && node.InstanceUUID == nil && node.PowerState != "" &&
		!node.Maintenance
}

func (s *Service) reserve(allocation *domain.Allocation, node *domain.Node) {
	allocation.NodeUUID, allocation.State = node.UUID, domain.AllocationActive
	node.AllocationID = allocation.UUID
	instance := allocation.UUID
	node.InstanceUUID = &instance
	if node.InstanceInfo == nil {
		node.InstanceInfo = map[string]any{}
	}
	traits := make([]any, len(allocation.Traits))
	for i, trait := range allocation.Traits {
		traits[i] = trait
	}
	node.InstanceInfo["traits"] = traits
	s.touch(node)
	now := s.now()
	allocation.UpdatedAt = &now
}

func (s *Service) failAllocation(allocation *domain.Allocation, reason string) {
	allocation.State = domain.AllocationError
	allocation.LastError = "Failed to process allocation " + allocation.UUID + ": " + reason + "."
	now := s.now()
	allocation.UpdatedAt = &now
}

// backfill attaches an allocation to a node that was deployed without one.
func (s *Service) backfill(allocation *domain.Allocation, node *domain.Node) error {
	if err := lock(node); err != nil {
		s.failAllocation(allocation, "")
		allocation.LastError = "Unexpected exception during allocation: " + err.Error()
		return err
	}
	var problems []string
	if node.ProvisionState != domain.StateActive {
		problems = append(problems, `Node must be in the "active" state, but the current state is "`+
			node.ProvisionState+`"`)
	}
	if hasText(allocation.ResourceClass) && !equalText(allocation.ResourceClass, node.ResourceClass) {
		problems = append(problems, "Resource class "+pythonString(optional(node.ResourceClass))+
			" does not match the requested resource class "+*allocation.ResourceClass)
	}
	if len(missingTraits(node, allocation.Traits)) > 0 {
		problems = append(problems, "List of traits "+Repr(node.Traits)+" does not match the requested traits "+
			Repr(allocation.Traits))
	}
	if len(allocation.CandidateNodes) > 0 && !slices.Contains(allocation.CandidateNodes, node.UUID) {
		problems = append(problems, "Candidate nodes must be empty or contain the target node, but got "+
			Repr(allocation.CandidateNodes))
	}
	if len(problems) > 0 {
		s.failAllocation(allocation, "Cannot backfill an allocation for node "+node.UUID+": "+
			strings.Join(problems, "; "))
		return refuse(KindInternal, "%s", allocation.LastError)
	}
	if node.InstanceUUID != nil && *node.InstanceUUID != allocation.UUID {
		s.failAllocation(allocation, "")
		allocation.LastError = "Node " + node.UUID + " is associated with instance " + *node.InstanceUUID + "."
		return conflict("%s", allocation.LastError)
	}
	if err := s.checkInstanceFree(allocation.UUID, node); err != nil {
		s.failAllocation(allocation, "")
		allocation.LastError = err.Error()
		return err
	}
	s.reserve(allocation, node)
	return nil
}

func (s *Service) visibleAllocation(caller Caller, ident, action string) (*domain.Allocation, error) {
	find := func(ident string) *domain.Allocation {
		if uuids.IsLike(ident) {
			return s.allocations[ident]
		}
		for _, allocation := range s.allocations {
			if matchesText(&ident, allocation.Name) {
				return allocation
			}
		}
		return nil
	}
	allocation := find(ident)
	if allocation == nil && caller.JSONSuffix {
		ident += ".json"
		allocation = find(ident)
	}
	missing := refuse(KindNotFound, "Allocation %s could not be found.", ident)
	if allocation == nil {
		return nil, missing
	}
	target := map[string]any{"allocation.owner": optional(allocation.Owner)}
	if err := s.authorize(caller, "allocation:get", target); err != nil {
		if kindOf(err) == KindForbidden {
			return nil, missing
		}
		return nil, err
	}
	return allocation, s.authorize(caller, action, target)
}

// Allocation returns one allocation.
func (s *Service) Allocation(caller Caller, ident string) (domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	allocation, err := s.visibleAllocation(caller, ident, "allocation:get")
	if err != nil {
		return domain.Allocation{}, err
	}
	return allocation.Clone(), nil
}

// AllocationAttributes are the fields of the allocation object.
func AllocationAttributes(allocation domain.Allocation) map[string]any {
	return map[string]any{
		"id": allocation.ID, "uuid": allocation.UUID, "created_at": timeText(&allocation.CreatedAt),
		"updated_at":      timeText(allocation.UpdatedAt),
		"candidate_nodes": append([]string{}, allocation.CandidateNodes...),
		"extra":           document(allocation.Extra), "last_error": orNull(allocation.LastError),
		"name": optional(allocation.Name), "owner": optional(allocation.Owner),
		"resource_class": optional(allocation.ResourceClass), "state": allocation.State,
		"traits": append([]string{}, allocation.Traits...), "node_uuid": orNull(allocation.NodeUUID),
	}
}

// AllocationFilter holds the query of an allocation list.
type AllocationFilter struct {
	Node          string
	ResourceClass *string
	State         *string
	Owner         *string
}

// Allocations lists the allocations of the caller.
func (s *Service) Allocations(caller Caller, filter AllocationFilter, page Page) ([]domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	requested := ""
	if filter.Owner != nil {
		requested = *filter.Owner
	}
	owner, err := s.listScope(caller, "allocation", requested)
	if err != nil {
		return nil, err
	}
	if filter.Owner != nil && caller.Minor < 60 {
		return nil, errNotAcceptable
	}
	var keys []string
	for key := range AllocationAttributes(domain.Allocation{}) {
		keys = append(keys, key)
	}
	limit, err := page.validate([]string{"extra", "candidate_nodes", "traits"}, keys)
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.allocations[page.Marker] == nil {
		return nil, refuse(KindNotFound, "Allocation %s could not be found.", page.Marker)
	}
	nodeUUID := ""
	// Ironic drops the node filter of a system-scoped request.
	if filter.Node != "" && !caller.system() {
		node := s.findNode(caller, filter.Node)
		if node == nil {
			return nil, invalid("Node %s could not be found.", filter.Node)
		}
		if err := s.authorize(caller, "node:get", ownership(node.Owner, node.Lessee)); err != nil {
			return nil, refuse(KindNotFound, "Resource could not be found.")
		}
		nodeUUID = node.UUID
	}
	var matched []*domain.Allocation
	for _, allocation := range s.allocationsByID() {
		if allocation.UUID == page.Marker || (owner == "" || matchesText(&owner, allocation.Owner)) &&
			(nodeUUID == "" || allocation.NodeUUID == nodeUUID) &&
			matchesText(filter.ResourceClass, allocation.ResourceClass) &&
			matchesText(filter.State, &allocation.State) {
			matched = append(matched, allocation)
		}
	}
	matched = paginate(matched, page, limit,
		func(allocation *domain.Allocation) string { return allocation.UUID },
		func(allocation *domain.Allocation) any { return AllocationAttributes(*allocation)[page.SortKey] })
	allocations := make([]domain.Allocation, len(matched))
	for i, allocation := range matched {
		allocations[i] = allocation.Clone()
	}
	return allocations, nil
}

// UpdateAllocation applies a JSON Patch to the name and the extra document.
func (s *Service) UpdateAllocation(caller Caller, ident string, body any) (domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := checkAllocationPatch(body); err != nil {
		return domain.Allocation{}, err
	}
	patch := freePatch(body)
	allocation, err := s.visibleAllocation(caller, ident, "allocation:update")
	if err != nil {
		return domain.Allocation{}, err
	}
	if err := patch.checkFields([]string{"name", "extra"}); err != nil {
		return domain.Allocation{}, err
	}
	for _, value := range patch.values("/name") {
		if name := pythonString(value); !falsy(value) && !IsLogicalName(name) {
			return domain.Allocation{}, invalid("Cannot update allocation with invalid name '%s'", name)
		}
	}
	patched, err := patch.apply(AllocationAttributes(allocation.Clone()))
	if err != nil {
		return domain.Allocation{}, err
	}
	schema := objectSchema{properties: map[string]property{"name": nullableText, "extra": nullableObject}}
	changed := map[string]any{"name": patched["name"], "extra": patched["extra"]}
	if err := schema.check("patch", changed); err != nil {
		return domain.Allocation{}, err
	}
	updated := allocation.Clone()
	updated.Name, updated.Extra = textOf(changed["name"]), documentOf(changed["extra"])
	if err := s.checkUniqueAllocation(&updated); err != nil {
		return domain.Allocation{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*allocation = updated
	return allocation.Clone(), nil
}

// DeleteAllocation frees the node of an allocation.
func (s *Service) DeleteAllocation(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	allocation, err := s.visibleAllocation(caller, ident, "allocation:delete")
	if err != nil {
		return err
	}
	return s.deallocate(allocation)
}

func (s *Service) deallocate(allocation *domain.Allocation) error {
	if node := s.nodes[allocation.NodeUUID]; node != nil {
		if err := lock(node); err != nil {
			return err
		}
		switch {
		case node.Maintenance:
		case node.InTransition():
			return conflict("Cannot remove allocation %s for node %s, because the node is in state %s where updates "+
				"are not allowed (and maintenance mode is off)", allocation.UUID, node.UUID, node.ProvisionState)
		case node.ProvisionState == domain.StateActive:
			return conflict("Cannot remove allocation %s for node %s, because the node is active (and maintenance "+
				"mode is off)", allocation.UUID, node.UUID)
		}
		node.AllocationID, node.InstanceUUID = "", nil
		s.touch(node)
	}
	delete(s.allocations, allocation.UUID)
	return nil
}

// NodeAllocation returns the allocation of a node. Ironic reads it as a list
// filtered by the node, which makes an unknown node an invalid request.
func (s *Service) NodeAllocation(caller Caller, ident string) (domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node := s.findNode(caller, ident)
	if node == nil {
		return domain.Allocation{}, invalid("Node %s could not be found.", ident)
	}
	err := s.authorize(caller, "node:get", ownership(node.Owner, node.Lessee))
	if err != nil && kindOf(err) == KindForbidden {
		return domain.Allocation{}, refuse(KindNotFound, "Resource could not be found.")
	}
	allocation, err := s.allocationOfNode(caller, ident, "allocation:get")
	if err != nil {
		return domain.Allocation{}, err
	}
	return allocation.Clone(), nil
}

// DeleteNodeAllocation frees a node by its own identifier.
func (s *Service) DeleteNodeAllocation(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	allocation, err := s.allocationOfNode(caller, ident, "allocation:delete")
	if err != nil {
		return err
	}
	return s.deallocate(allocation)
}

func (s *Service) allocationOfNode(caller Caller, ident, action string) (*domain.Allocation, error) {
	node, err := s.visibleNode(caller, ident, "node:get")
	if err != nil {
		return nil, err
	}
	allocation := s.allocations[node.AllocationID]
	if allocation == nil {
		return nil, refuse(KindNotFound, "Allocation for node %s was not found", ident)
	}
	target := map[string]any{"allocation.owner": optional(allocation.Owner)}
	return allocation, s.authorize(caller, action, target)
}
