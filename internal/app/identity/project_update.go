package identity

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func (s *Service) UpdateProject(token, projectID string, request map[string]any) (domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.ProjectRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:update_project",
		PathParams: map[string]string{"project_id": projectID},
		Target:     s.projectTarget(projectID),
	}); err != nil {
		return domain.ProjectRecord{}, err
	}
	changes, _ := request["project"].(map[string]any)
	changes = clone(changes)
	if id, given := changes["id"]; given && id != nil && id != projectID {
		return domain.ProjectRecord{}, ValidationError{Message: "Cannot change ID"}
	}
	original, found := s.resources.GetProject(projectID)
	if !found {
		return domain.ProjectRecord{}, NotFoundError{Kind: "project", ID: projectID}
	}
	return s.updateProject(original, changes)
}

func (s *Service) updateProject(original domain.ProjectRecord, changes map[string]any) (domain.ProjectRecord, error) {
	if domainID, given := changes["domain_id"]; given && domainID != nilIfEmpty(original.DomainID) {
		return domain.ProjectRecord{}, ValidationError{Message: "Cannot change Domain ID"}
	}
	if enabled, given := changes["enabled"]; given && enabled == nil {
		delete(changes, "enabled")
	}
	if err := checkImmutableUpdate(original, changes); err != nil {
		return domain.ProjectRecord{}, err
	}
	if parentID, given := changes["parent_id"]; given && parentID != nilIfEmpty(original.ParentID) {
		return domain.ProjectRecord{}, RefusedError{Message: "Update of `parent_id` is not allowed."}
	}
	if isDomain, given := changes["is_domain"]; given && !pythonEqualsBool(isDomain, original.IsDomain) {
		return domain.ProjectRecord{}, ValidationError{Message: "Update of `is_domain` is not allowed."}
	}

	updated := original.Clone()
	for key, value := range changes {
		switch key {
		case "id", "domain_id", "parent_id", "is_domain":
		case "name":
			name, _ := value.(string)
			if name != original.Name {
				name = pythontext.TrimSpace(name)
			}
			updated.Name = name
		case "description":
			updated.Description = nil
			if text, ok := value.(string); ok {
				updated.Description = &text
			}
		case "enabled":
			updated.Enabled = boolValue(value, original.Enabled)
		case "tags":
			updated.Tags = []string{}
			for _, tag := range value.([]any) {
				updated.Tags = append(updated.Tags, tag.(string))
			}
		case "options":
			updated.Options = mergeOptions(original.Options, value)
		default:
			if updated.Extra == nil {
				updated.Extra = domain.Attributes{}
			}
			updated.Extra[key] = value
		}
	}

	if !original.Enabled && updated.Enabled {
		for _, parent := range s.resources.ListProjectParents(original.ID) {
			if !parent.Enabled {
				return domain.ProjectRecord{}, RefusedError{
					Message: "Cannot enable project " + original.ID + " since it has disabled parents",
				}
			}
		}
	}
	if original.Enabled && !updated.Enabled && !original.IsDomain {
		for _, child := range s.resources.ListProjectSubtree(original.ID) {
			if child.Enabled {
				return domain.ProjectRecord{}, RefusedError{Message: fmt.Sprintf(
					"Cannot disable project %s since its subtree contains enabled projects.", original.ID)}
			}
		}
	}
	if !s.resources.UpdateProject(updated) {
		return domain.ProjectRecord{}, projectConflict(original, changes)
	}
	stored, _ := s.resources.GetProject(original.ID)
	return stored, nil
}

func checkImmutableUpdate(original domain.ProjectRecord, changes map[string]any) error {
	if !original.Immutable() {
		return nil
	}
	kind := "project"
	if original.IsDomain {
		kind = "domain"
		if changes["is_domain"] == true && !truthy(changes["domain_id"]) && !truthy(changes["parent_id"]) {
			changes = clone(changes)
			delete(changes, "is_domain")
			delete(changes, "domain_id")
			delete(changes, "parent_id")
		}
	}
	options, _ := changes["options"].(map[string]any)
	immutable, given := options[domain.ImmutableOption]
	if len(changes) > 1 || !given || (immutable != nil && immutable != false) {
		return RefusedError{Message: "Unable to update immutable " + kind + " resource: `" + original.ID +
			". Set resource option \"immutable\" to false first."}
	}
	return nil
}

func projectConflict(original domain.ProjectRecord, changes map[string]any) error {
	name, _ := changes["name"].(string)
	if original.IsDomain {
		return ConflictError{Kind: "project", Details: "it is not permitted to have two " +
			"projects acting as domains with the same name: " + name}
	}
	id := original.ID
	if given, ok := changes["id"].(string); ok && given != "" {
		id = given
	}
	return ConflictError{Kind: "project", Details: fmt.Sprintf(
		"it is not permitted to have two projects with either the same name or same id in the same domain: "+
			"name is %s, project id %s", name, id)}
}

func pythonEqualsBool(value any, flag bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed == flag
	case int64:
		return (typed == 1 && flag) || (typed == 0 && !flag)
	case float64:
		return (typed == 1 && flag) || (typed == 0 && !flag)
	}
	return false
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	}
	return true
}

func clone(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
