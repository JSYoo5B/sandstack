package identity

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const maxProjectTreeDepth = 5

var ErrResourceGeneration = errors.New("identity resource ID generation failed")

func (s *Service) ListTokenProjects(token string) ([]domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:get_auth_projects"}); err != nil {
		return nil, err
	}
	return s.projectsByID(s.tokenGraph(current.record).ProjectIDsForUser(current.user.ID)), nil
}

func (s *Service) ListUserProjects(
	token, userID string, filters ListFilters, limitText string,
) ([]domain.ProjectRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:list_user_projects",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
		Filters:    filters.Policy,
	}); err != nil {
		return nil, ListPage{}, err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return nil, ListPage{}, NotFoundError{Kind: "user", ID: userID}
	}
	projects, err := filterByController(s.projectsForUser(userID), filters.Filters, ProjectTarget)
	if err != nil {
		return nil, ListPage{}, err
	}
	return controllerLimitPage(projects, limitText)
}

func (s *Service) projectsForUser(userID string) []domain.ProjectRecord {
	return s.projectsByID(s.assignmentGraph().ProjectIDsForUser(userID))
}

func (s *Service) projectsByID(ids []string) []domain.ProjectRecord {
	projects := []domain.ProjectRecord{}
	for _, projectID := range ids {
		if project, found := s.resources.GetProject(projectID); found {
			projects = append(projects, project)
		}
	}
	return projects
}

func (s *Service) GetProject(token, projectID string) (domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.readProject(token, "identity:get_project", projectID)
}

func (s *Service) ListProjectTags(token, projectID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	project, err := s.readProject(token, "identity:list_project_tags", projectID)
	if err != nil {
		return nil, err
	}
	tags := slices.Clone(project.Tags)
	if tags == nil {
		tags = []string{}
	}
	return tags, nil
}

func (s *Service) readProject(token, action, projectID string) (domain.ProjectRecord, error) {
	current, err := s.session(token)
	if err != nil {
		return domain.ProjectRecord{}, err
	}
	return s.readProjectAs(current, action, projectID)
}

func (s *Service) readProjectAs(current session, action, projectID string) (domain.ProjectRecord, error) {
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"project_id": projectID},
		Target:     s.projectTarget(projectID),
	}); err != nil {
		return domain.ProjectRecord{}, err
	}
	project, found := s.resources.GetProject(projectID)
	if !found {
		return domain.ProjectRecord{}, NotFoundError{Kind: "project", ID: projectID}
	}
	return project, nil
}

func (s *Service) projectTarget(projectID string) map[string]any {
	project, found := s.resources.GetProject(projectID)
	if !found {
		return map[string]any{}
	}
	return map[string]any{"project": ProjectTarget(project)}
}

func (s *Service) CreateProject(token string, request map[string]any) (domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.ProjectRecord{}, err
	}
	body, given := request["project"].(map[string]any)
	if !given {
		body = map[string]any{}
	}
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_project",
		Target: map[string]any{"project": body},
		Body:   request,
	}); err != nil {
		return domain.ProjectRecord{}, err
	}
	if _, named := body["name"].(string); !named {
		return domain.ProjectRecord{}, ErrUnexpected
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.ProjectRecord{}, err
	}

	description := ""
	project := domain.ProjectRecord{
		ID: id, Description: &description, Enabled: true, Tags: []string{}, Options: domain.Attributes{},
	}
	extra := domain.Attributes{}
	for key, value := range body {
		switch key {
		case "id":
		case "name":
			project.Name = pythontext.TrimSpace(value.(string))
		case "domain_id":
			project.DomainID, _ = value.(string)
		case "parent_id":
			project.ParentID, _ = value.(string)
		case "description":
			project.Description = nil
			if given, ok := value.(string); ok {
				project.Description = &given
			}
		case "enabled":
			project.Enabled = boolValue(value, true)
		case "is_domain":
			project.IsDomain = boolValue(value, false)
		case "tags":
			for _, tag := range value.([]any) {
				project.Tags = append(project.Tags, tag.(string))
			}
		case "options":
			project.Options = attributesOf(value)
		default:
			extra[normalizeDomainKey(key)] = value
		}
	}
	project.Extra = extra
	if project.IsDomain {
		return s.createDomainProject(project)
	}
	if project.DomainID == "" {
		project.DomainID = DefaultDomainID
		if current.domain != nil {
			project.DomainID = current.domain.ID
		}
	}
	if project.ParentID == "" {
		project.ParentID = project.DomainID
	}
	if err := s.checkProjectPlacement(project); err != nil {
		return domain.ProjectRecord{}, err
	}
	if !s.resources.CreateProject(project) {
		return domain.ProjectRecord{}, ConflictError{Kind: "project", Details: fmt.Sprintf(
			"it is not permitted to have two projects with either the same name or same id in the same domain: "+
				"name is %s, project id %s", project.Name, project.ID)}
	}
	created, _ := s.resources.GetProject(project.ID)
	return created, nil
}

func (s *Service) createDomainProject(project domain.ProjectRecord) (domain.ProjectRecord, error) {
	if federatedDomain(project.Name) {
		return domain.ProjectRecord{}, ErrUnexpected
	}
	if project.ParentID != "" || project.DomainID != "" {
		return domain.ProjectRecord{}, ValidationError{Message: "only root projects are allowed to act as domains."}
	}
	project.DomainID = ""
	if !s.resources.CreateDomain(project.Domain()) {
		return domain.ProjectRecord{}, ConflictError{Kind: "project", Details: "it is not permitted to have two " +
			"projects acting as domains with the same name: " + project.Name}
	}
	created, _ := s.resources.GetProject(project.ID)
	return created, nil
}

func (s *Service) checkProjectPlacement(project domain.ProjectRecord) error {
	namespace, found := s.resources.GetDomain(project.DomainID)
	if !found {
		return ValidationError{Message: NotFoundError{Kind: "domain", ID: project.DomainID}.Error()}
	}
	parent, found := s.resources.GetProject(project.ParentID)
	if !found {
		return ValidationError{Message: NotFoundError{Kind: "project", ID: project.ParentID}.Error()}
	}
	if parent.IsDomain && parent.ID != namespace.ID {
		return ValidationError{Message: fmt.Sprintf("Cannot create project, the parent (%s) is acting as a domain, "+
			"but this project's domain id (%s) does not match the parent's id.", parent.ID, namespace.ID)}
	}
	if !parent.IsDomain && parent.DomainID != namespace.ID {
		return ValidationError{Message: fmt.Sprintf("Cannot create project, since it specifies its domain_id %s, "+
			"but specifies a parent in a different domain (%s).", namespace.ID, parent.DomainID)}
	}
	lineage := append(s.resources.ListProjectParents(parent.ID), parent)
	for _, ancestor := range lineage {
		if !ancestor.Enabled {
			return ValidationError{
				Message: "cannot create a project in a branch containing a disabled project: " + ancestor.ID,
			}
		}
	}
	if len(lineage) > maxProjectTreeDepth {
		return RefusedError{Message: "Max hierarchy depth reached for " + parent.ID + " branch."}
	}
	return nil
}

func (s *Service) DeleteProject(token, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:delete_project",
		PathParams: map[string]string{"project_id": projectID},
		Target:     s.projectTarget(projectID),
	}); err != nil {
		return err
	}
	project, found := s.resources.GetProject(projectID)
	if !found {
		return NotFoundError{Kind: "project", ID: projectID}
	}
	kind := "project"
	if project.IsDomain {
		kind = "domain"
	}
	if project.Immutable() {
		return RefusedError{Message: "Unable to delete immutable " + kind + " resource: `" + projectID +
			". Set resource option \"immutable\" to false first."}
	}
	if project.IsDomain && project.Enabled {
		return ValidationError{Message: "cannot delete an enabled project acting as a domain. " +
			"Please disable the project " + projectID + " first."}
	}
	if project.IsDomain {
		return s.purgeDomain(projectID)
	}
	if len(s.resources.ListProjectSubtree(projectID)) > 0 {
		return RefusedError{Message: "Cannot delete the project " + projectID + " since it is not a leaf in the " +
			"hierarchy. Use the cascade option if you want to delete a whole subtree."}
	}
	if !s.resources.DeleteProject(projectID) {
		return NotFoundError{Kind: "project", ID: projectID}
	}
	s.purgeProjectDelegations(projectID)
	s.emitRevocation(domain.RevocationEvent{ProjectID: &projectID})
	return nil
}

func (s *Service) newResourceID() (string, error) {
	if s.resourceIDs == nil {
		return "", ErrResourceGeneration
	}
	id := s.resourceIDs()
	if id == "" {
		return "", ErrResourceGeneration
	}
	return id, nil
}

func falseString(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "f", "false", "n", "no", "off":
		return true
	}
	return false
}

func boolValue(value any, defaultValue bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(typed) {
		case "true", "1", "t", "on", "y", "yes":
			return true
		case "false", "0", "f", "off", "n", "no":
			return false
		}
	}
	return defaultValue
}

func attributesOf(value any) domain.Attributes {
	mapping, _ := value.(map[string]any)
	attributes := domain.Attributes{}
	for key, item := range mapping {
		attributes[key] = item
	}
	return attributes
}
