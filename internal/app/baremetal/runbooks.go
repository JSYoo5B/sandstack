package baremetal

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const runbookTraitsVersion = 112

// The schemas of a runbook. From microversion 1.112 its name is free, and its
// traits say on which nodes it may run.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/runbook.py
var (
	runbookStepSchema = &jsonRule{
		types: []string{"object"}, closed: true,
		required: []string{"interface", "step", "order"},
		members: map[string]*jsonRule{
			"interface": {types: []string{"string"}, enum: append(slices.Clone(stepInterfaces), "network")},
			"step":      stepName, "args": {types: []string{"object"}}, "order": stepOrder,
		},
	}
	namedRunbookSchema = objectSchema{
		required: []string{"steps", "name"},
		properties: map[string]property{
			"uuid": nullableText, "name": traitName, "steps": stepList(runbookStepSchema),
			"disable_ramdisk": strictBoolean, "extra": nullableObject, "public": strictBoolean,
			"owner": {types: nullableText.types, maxLength: 255},
		},
	}
	runbookSchema = withFields(namedRunbookSchema, map[string]property{
		"name": {
			types: []string{"string"}, minLength: 1, maxLength: 255,
			pattern: regexp.MustCompile(`^[A-Za-z0-9\-._~]+$`),
		},
		"description": {types: nullableText.types, maxLength: 255},
	})
	strictBoolean = property{types: []string{"boolean", "null"}}

	runbookPatchFields = []string{"disable_ramdisk", "extra", "name", "owner", "public", "steps"}
	errRunbookOwner    = "There cannot be an owner for a public runbook"
)

// RunbookAttributes are the fields of a runbook, without its secrets.
func RunbookAttributes(runbook domain.Runbook) map[string]any {
	return map[string]any{
		"id": runbook.ID, "uuid": runbook.UUID, "created_at": timeText(&runbook.CreatedAt),
		"updated_at": timeText(runbook.UpdatedAt), "name": runbook.Name, "extra": document(runbook.Extra),
		"description": optional(runbook.Description), "public": runbook.Public, "owner": optional(runbook.Owner),
		"disable_ramdisk": runbook.DisableRamdisk, "steps": maskedSteps(runbook.Steps),
		"traits": append([]string{}, runbook.Traits...),
	}
}

// ShowsRunbookTraits reports whether a microversion knows the traits and the
// description of a runbook.
func ShowsRunbookTraits(minor int) bool { return minor >= runbookTraitsVersion }

func runbookNotFound(ident string) error {
	return refuse(KindNotFound, "Runbook %s could not be found.", ident)
}

// findRunbook finds a runbook by its UUID or name.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py#L725-L743
func (s *Service) findRunbook(ident string) (*domain.Runbook, error) {
	if uuids.IsLike(ident) {
		if runbook := s.runbooks[ident]; runbook != nil {
			return runbook, nil
		}
		return nil, runbookNotFound(ident)
	}
	if !IsLogicalName(ident) {
		return nil, invalid("Expected a logical name or UUID but received %s.", ident)
	}
	for _, runbook := range s.runbooks {
		if runbook.Name == ident {
			return runbook, nil
		}
	}
	return nil, runbookNotFound(ident)
}

func (s *Service) authorizeRunbook(caller Caller, runbook *domain.Runbook, action string) error {
	return s.authorize(caller, action, map[string]any{"runbook.owner": optional(runbook.Owner)})
}

// readableRunbook finds a runbook. Everyone may read and use a public one.
func (s *Service) readableRunbook(caller Caller, ident, action string) (*domain.Runbook, error) {
	runbook, err := s.findRunbook(ident)
	if err != nil || runbook.Public {
		return runbook, err
	}
	return runbook, s.authorizeRunbook(caller, runbook, action)
}

func (s *Service) checkUniqueRunbook(runbook *domain.Runbook) error {
	for _, other := range s.runbooks {
		switch {
		case other.ID == runbook.ID:
		case other.Name == runbook.Name:
			return conflict("A runbook with name %s already exists.", runbook.Name)
		case other.UUID == runbook.UUID:
			return conflict("A runbook with UUID %s already exists.", runbook.UUID)
		}
	}
	return nil
}

func storeRunbook(runbook *domain.Runbook, body map[string]any, steps []map[string]any) {
	runbook.Name, _ = body["name"].(string)
	runbook.Description, runbook.Owner = textOf(body["description"]), textOf(body["owner"])
	runbook.Public, _ = body["public"].(bool)
	runbook.DisableRamdisk, _ = body["disable_ramdisk"].(bool)
	runbook.Extra, runbook.Steps = domain.CloneDocument(documentOf(body["extra"])), steps
}

// CreateRunbook adds a runbook. A caller without system scope owns the runbook
// and cannot make it public.
func (s *Service) CreateRunbook(caller Caller, body map[string]any) (domain.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "runbook:create", nil); err != nil {
		return domain.Runbook{}, err
	}
	schema := namedRunbookSchema
	if ShowsRunbookTraits(caller.Minor) {
		schema = runbookSchema
	}
	if err := checkStepBody(schema, "runbook", body); err != nil {
		return domain.Runbook{}, err
	}
	steps, err := storedSteps(body["steps"], "order")
	if err != nil {
		return domain.Runbook{}, err
	}
	runbook := &domain.Runbook{CreatedAt: s.now()}
	storeRunbook(runbook, body, steps)
	if !caller.system() {
		project := caller.project()
		if hasText(runbook.Owner) && *runbook.Owner != project {
			return domain.Runbook{}, invalid("Cannot create a runbook as a project scoped admin with an owner other " +
				"than your own project.")
		}
		if project != "" && runbook.Public {
			return domain.Runbook{}, invalid("Cannot create a public runbook as a project scoped admin.")
		}
		runbook.Owner = textOf(orNull(project))
	}
	runbook.UUID, _ = body["uuid"].(string)
	if runbook.UUID == "" {
		runbook.UUID = s.newUUID()
	}
	if err := s.checkUniqueRunbook(runbook); err != nil {
		return domain.Runbook{}, err
	}
	runbook.ID = s.nextID()
	s.runbooks[runbook.UUID] = runbook
	return runbook.Clone(), nil
}

// Runbook returns one runbook by its UUID or name.
func (s *Service) Runbook(caller Caller, ident string) (domain.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	runbook, err := s.readableRunbook(caller, ident, "runbook:get")
	if err != nil {
		return domain.Runbook{}, err
	}
	return runbook.Clone(), nil
}

// Runbooks lists every runbook, or the public ones and those of the project of
// the caller. Ironic reads its "project" argument as a boolean and compares it
// with the owner, so for a system reader it leaves the public ones.
func (s *Service) Runbooks(caller Caller, ownProject bool, page Page) ([]domain.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	requested := ""
	if ownProject {
		requested = "True"
	}
	project, err := s.listScope(caller, "runbook", requested)
	if err != nil {
		return nil, err
	}
	limit, err := page.validate([]string{"extra", "steps", "traits"}, []string{
		"id", "uuid", "name", "description", "public", "owner", "disable_ramdisk", "created_at", "updated_at",
	})
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.runbooks[page.Marker] == nil {
		return nil, runbookNotFound(page.Marker)
	}
	stored := byID(s.runbooks, func(runbook *domain.Runbook) int { return runbook.ID })
	stored = slices.DeleteFunc(stored, func(runbook *domain.Runbook) bool {
		visible := project == "" || runbook.Public || matchesText(&project, runbook.Owner)
		return runbook.UUID != page.Marker && !visible
	})
	stored = paginate(stored, page, limit,
		func(runbook *domain.Runbook) string { return runbook.UUID },
		func(runbook *domain.Runbook) any { return RunbookAttributes(*runbook)[page.SortKey] })
	runbooks := make([]domain.Runbook, len(stored))
	for i, runbook := range stored {
		runbooks[i] = runbook.Clone()
	}
	return runbooks, nil
}

// authorizePatch enforces the rules of the owner, of the public flag, and of
// everything else in the order in which the patch touches them.
func (s *Service) authorizePatch(caller Caller, runbook *domain.Runbook, patch patchDocument) error {
	var actions []string
	generic := false
	for _, operation := range patch {
		switch {
		case strings.HasPrefix(operation.path, "/owner"):
			actions = append(actions, "runbook:update:owner")
		case strings.HasPrefix(operation.path, "/public"):
			actions = append(actions, "runbook:update:public")
		default:
			generic = true
		}
	}
	if generic || len(actions) == 0 {
		actions = append(actions, "runbook:update")
	}
	for _, action := range actions {
		if err := s.authorizeRunbook(caller, runbook, action); err != nil {
			return err
		}
	}
	return nil
}

// UpdateRunbook applies a JSON Patch. Changing the public flag drops the owner.
func (s *Service) UpdateRunbook(caller Caller, ident string, body any) (domain.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.Runbook{}, err
	}
	fields := runbookPatchFields
	if ShowsRunbookTraits(caller.Minor) {
		fields = append(slices.Clone(fields), "description")
	}
	if err := patch.checkFields(fields); err != nil {
		return domain.Runbook{}, err
	}
	runbook, err := s.findRunbook(ident)
	if err != nil {
		return domain.Runbook{}, err
	}
	if err := s.authorizePatch(caller, runbook, patch); err != nil {
		return domain.Runbook{}, err
	}
	attributes := RunbookAttributes(runbook.Clone())
	attributes["steps"] = stepValues(runbook.Steps)
	public := patch.values("/public")
	if len(patch.values("/owner")) > 0 {
		if runbook.Public && len(public) == 0 || len(public) > 0 && public[0] == true {
			return domain.Runbook{}, invalid("Couldn't apply patch '%s'. Reason: %s", patch.repr(), errRunbookOwner)
		}
	}
	if len(public) > 0 {
		attributes["owner"] = nil
	}
	patched, err := patch.hiding("steps").apply(attributes)
	if err != nil {
		return domain.Runbook{}, err
	}
	keepKnown(patched, runbookSchema)
	if err := pruneSteps(patched["steps"], runbookStepSchema); err != nil {
		return domain.Runbook{}, err
	}
	if err := checkStepBody(runbookSchema, "patch", patched); err != nil {
		return domain.Runbook{}, err
	}
	steps, err := storedSteps(patched["steps"], "order")
	if err != nil {
		return domain.Runbook{}, err
	}
	updated := runbook.Clone()
	storeRunbook(&updated, patched, mergeSteps(runbook.Steps, steps))
	if err := s.checkUniqueRunbook(&updated); err != nil {
		return domain.Runbook{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*runbook = updated
	return runbook.Clone(), nil
}

// repr is Python's repr() of the whole patch.
func (p patchDocument) repr() string {
	items := make([]any, len(p))
	for i, operation := range p {
		items[i] = operation.raw
	}
	return Repr(items)
}

// DeleteRunbook removes a runbook.
func (s *Service) DeleteRunbook(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	runbook, err := s.findRunbook(ident)
	if err != nil {
		return err
	}
	if err := s.authorizeRunbook(caller, runbook, "runbook:delete"); err != nil {
		return err
	}
	delete(s.runbooks, runbook.UUID)
	return nil
}

// RunbookTraits lists the traits of a runbook.
func (s *Service) RunbookTraits(caller Caller, ident string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	runbook, err := s.readableRunbook(caller, ident, "runbook:get")
	if err != nil {
		return nil, err
	}
	return append([]string{}, runbook.Traits...), nil
}

// PutRunbookTraits adds the trait of the path, or replaces every trait with
// those of the body.
func (s *Service) PutRunbookTraits(caller Caller, ident, trait string, body any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if trait != "" {
		if message := traitRefusal(trait); message != "" {
			return invalid("Schema error for trait: %s", message)
		}
	}
	schema := objectSchema{properties: map[string]property{"traits": {types: []string{"array"}, check: refuseTraits}}}
	if err := schema.check("body", body); err != nil {
		return err
	}
	runbook, err := s.findRunbook(ident)
	if err != nil {
		return err
	}
	if err := s.authorizeRunbook(caller, runbook, "runbook:update"); err != nil {
		return err
	}
	replacement, replaces := documentOf(body)["traits"].([]any)
	if (trait != "") == replaces {
		return invalid("A single runbook trait may be added via PUT /v1/runbooks/<runbook identifier>/traits/<trait> " +
			"with no body, or all runbook traits may be replaced via PUT /v1/runbooks/<runbook identifier>/traits " +
			"with the list of traits specified in the request body.")
	}
	names := textList(replacement)
	if trait != "" {
		names = append(slices.Clone(runbook.Traits), trait)
	}
	slices.Sort(names)
	runbook.Traits = slices.Compact(names)
	return nil
}

// RemoveRunbookTrait removes one trait, or all of them when trait is empty. A
// trait that the runbook lacks is no error.
func (s *Service) RemoveRunbookTrait(caller Caller, ident, trait string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	runbook, err := s.findRunbook(ident)
	if err != nil {
		return err
	}
	if err := s.authorizeRunbook(caller, runbook, "runbook:update"); err != nil {
		return err
	}
	runbook.Traits = slices.DeleteFunc(slices.Clone(runbook.Traits), func(name string) bool {
		return trait == "" || name == trait
	})
	return nil
}

// useRunbook puts the steps of a runbook into a provision request. The node
// must have a trait of the runbook, or before microversion 1.112 its name.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) useRunbook(
	caller Caller, node *domain.Node, request ProvisionRequest,
) (ProvisionRequest, error) {
	if caller.Minor < 92 {
		return request, errNotAcceptable
	}
	runbook, err := s.readableRunbook(caller, request.Runbook, "runbook:use")
	if err != nil {
		return request, err
	}
	shared := slices.ContainsFunc(runbook.Traits, func(trait string) bool { return slices.Contains(node.Traits, trait) })
	switch {
	case !ShowsRunbookTraits(caller.Minor) && !slices.Contains(node.Traits, runbook.Name):
		return request, invalid("This runbook has not been approved for use on this node %s. Please ask an "+
			"administrator to add it to your node traits.", node.UUID)
	case !ShowsRunbookTraits(caller.Minor):
	case len(runbook.Traits) == 0:
		return request, invalid("Runbook %s has no traits configured. Please ask an administrator to add traits to "+
			"the runbook.", runbook.UUID)
	case !shared:
		return request, invalid("This runbook has not been approved for use on this node %s. The node does not have "+
			"any of the runbook's traits %s. Please ask an administrator to add a matching trait to your node.",
			node.UUID, Repr(runbook.Traits))
	}
	given := &request.CleanSteps
	if request.Target == "service" {
		given = &request.ServiceSteps
	}
	if request.Target == "clean" || request.Target == "service" {
		if len(*given) > 0 {
			return request, invalid(`Please provide either "%s_steps" or a runbook, but not both.`, request.Target)
		}
		*given = stepValues(runbook.Steps)
	}
	disable := runbook.DisableRamdisk
	request.DisableRamdisk = &disable
	return request, nil
}
