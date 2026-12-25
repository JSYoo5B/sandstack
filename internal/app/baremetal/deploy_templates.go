package baremetal

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// traitName is a resource name that must be a trait.
var traitName = property{check: traitRefusal}

// deployTemplateSchema is the schema of a deploy template. Ironic accepts a
// description, which the resource has no place for, and drops it.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/deploy_template.py
var deployTemplateSchema = objectSchema{
	required: []string{"steps", "name"},
	properties: map[string]property{
		"description": {types: nullableText.types, maxLength: 255},
		"extra":       nullableObject, "uuid": nullableText,
		"name": traitName, "steps": stepList(deployStepSchema),
	},
}

// DeployTemplateAttributes are the fields of a template, without its secrets.
func DeployTemplateAttributes(template domain.DeployTemplate) map[string]any {
	return map[string]any{
		"id": template.ID, "uuid": template.UUID, "created_at": timeText(&template.CreatedAt),
		"updated_at": timeText(template.UpdatedAt), "name": template.Name, "extra": document(template.Extra),
		"steps": maskedSteps(template.Steps),
	}
}

func (s *Service) templateNamed(ident string) *domain.DeployTemplate {
	if uuids.IsLike(ident) {
		return s.templates[ident]
	}
	for _, template := range s.templates {
		if template.Name == ident {
			return template
		}
	}
	return nil
}

func (s *Service) findTemplate(caller Caller, ident string) (*domain.DeployTemplate, error) {
	template := s.templateNamed(ident)
	if template == nil && caller.JSONSuffix {
		ident += ".json"
		template = s.templateNamed(ident)
	}
	if template == nil {
		return nil, templateNotFound(ident)
	}
	return template, nil
}

func templateNotFound(ident string) error {
	return refuse(KindNotFound, "Deploy template %s could not be found.", ident)
}

func (s *Service) checkUniqueTemplate(template *domain.DeployTemplate) error {
	for _, other := range s.templates {
		switch {
		case other.ID == template.ID:
		case other.Name == template.Name:
			return conflict("A deploy template with name %s already exists.", template.Name)
		case other.UUID == template.UUID:
			return conflict("A deploy template with UUID %s already exists.", template.UUID)
		}
	}
	return nil
}

// CreateDeployTemplate adds a deploy template.
func (s *Service) CreateDeployTemplate(caller Caller, body map[string]any) (domain.DeployTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := checkStepBody(deployTemplateSchema, "template", body); err != nil {
		return domain.DeployTemplate{}, err
	}
	if err := s.authorize(caller, "deploy_template:create", nil); err != nil {
		return domain.DeployTemplate{}, err
	}
	steps, err := storedSteps(body["steps"], "priority")
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	template := &domain.DeployTemplate{
		CreatedAt: s.now(), Steps: steps, Extra: domain.CloneDocument(documentOf(body["extra"])),
	}
	template.Name, _ = body["name"].(string)
	template.UUID, _ = body["uuid"].(string)
	if template.UUID == "" {
		template.UUID = s.newUUID()
	}
	if err := s.checkUniqueTemplate(template); err != nil {
		return domain.DeployTemplate{}, err
	}
	template.ID = s.nextID()
	s.templates[template.UUID] = template
	return template.Clone(), nil
}

// DeployTemplate returns one template by its UUID or name.
func (s *Service) DeployTemplate(caller Caller, ident string) (domain.DeployTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "deploy_template:get", nil); err != nil {
		return domain.DeployTemplate{}, err
	}
	template, err := s.findTemplate(caller, ident)
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	return template.Clone(), nil
}

// DeployTemplates lists every template.
func (s *Service) DeployTemplates(caller Caller, page Page) ([]domain.DeployTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "deploy_template:get", nil); err != nil {
		return nil, err
	}
	limit, err := page.validate([]string{"extra", "steps"}, []string{"id", "uuid", "name", "created_at", "updated_at"})
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.templates[page.Marker] == nil {
		return nil, templateNotFound(page.Marker)
	}
	stored := paginate(s.templatesByID(), page, limit,
		func(template *domain.DeployTemplate) string { return template.UUID },
		func(template *domain.DeployTemplate) any { return DeployTemplateAttributes(*template)[page.SortKey] })
	templates := make([]domain.DeployTemplate, len(stored))
	for i, template := range stored {
		templates[i] = template.Clone()
	}
	return templates, nil
}

func (s *Service) templatesByID() []*domain.DeployTemplate {
	return byID(s.templates, func(template *domain.DeployTemplate) int { return template.ID })
}

// UpdateDeployTemplate applies a JSON Patch.
func (s *Service) UpdateDeployTemplate(caller Caller, ident string, body any) (domain.DeployTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	if err := s.authorize(caller, "deploy_template:update", nil); err != nil {
		return domain.DeployTemplate{}, err
	}
	if err := patch.checkFields([]string{"extra", "name", "steps", "description"}); err != nil {
		return domain.DeployTemplate{}, err
	}
	template, err := s.findTemplate(caller, ident)
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	attributes := DeployTemplateAttributes(template.Clone())
	attributes["steps"] = stepValues(template.Steps)
	patched, err := patch.hiding("steps").apply(attributes)
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	keepKnown(patched, deployTemplateSchema)
	if err := pruneSteps(patched["steps"], deployStepSchema); err != nil {
		return domain.DeployTemplate{}, err
	}
	if err := checkStepBody(deployTemplateSchema, "patch", patched); err != nil {
		return domain.DeployTemplate{}, err
	}
	steps, err := storedSteps(patched["steps"], "priority")
	if err != nil {
		return domain.DeployTemplate{}, err
	}
	updated := template.Clone()
	updated.Name, _ = patched["name"].(string)
	updated.Extra, updated.Steps = documentOf(patched["extra"]), mergeSteps(template.Steps, steps)
	if err := s.checkUniqueTemplate(&updated); err != nil {
		return domain.DeployTemplate{}, err
	}
	now := s.now()
	updated.UpdatedAt = &now
	*template = updated
	return template.Clone(), nil
}

// DeleteDeployTemplate removes a template.
func (s *Service) DeleteDeployTemplate(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "deploy_template:delete", nil); err != nil {
		return err
	}
	template, err := s.findTemplate(caller, ident)
	if err != nil {
		return err
	}
	delete(s.templates, template.UUID)
	return nil
}

// templateSteps are the steps that the templates matching the instance traits
// add to a deployment, or the reason why Ironic refuses them. The fake driver
// knows the step "deploy" only, and other steps are skipped.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/steps.py
func (s *Service) templateSteps(node *domain.Node) (steps []map[string]any, refusal string) {
	wanted := textList(node.InstanceInfo["traits"])
	var names, problems []string
	for _, template := range s.templatesByID() {
		if !slices.Contains(wanted, template.Name) {
			continue
		}
		names = append(names, template.Name)
		for _, step := range template.Steps {
			if stepID(step) != "deploy.deploy" {
				continue
			}
			steps = append(steps, domain.CloneDocument(step))
			problems = append(problems, stepArgumentProblems("deploy", step, "")...)
			if priority, _ := parseInteger(step["priority"]); priority != nil && priority.Sign() > 0 {
				problems = append(problems, "deploy step deploy on interface deploy is a core step and cannot be "+
					"overridden by user steps. It may be disabled by setting the priority to 0")
			}
		}
	}
	if len(steps) > 1 {
		problems = append(problems, "deploy steps from all deploy templates matching this node's instance traits "+
			"cannot have the same interface and step. Duplicate deploy steps for deploy.deploy")
	}
	if len(problems) == 0 {
		return steps, ""
	}
	return nil, "Validation of deploy steps from deploy templates matching this node's instance traits failed. " +
		"Matching deploy templates: " + strings.Join(names, ",") + ". Errors: " + strings.Join(problems, "; ")
}
