package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type ProjectTagChecks struct {
	Tag  func() error
	List func(tags []string) error
}

func (s *Service) GetProjectTag(token, projectID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	project, err := s.readProject(token, "identity:get_project_tag", projectID)
	if err != nil {
		return err
	}
	if !project.HasTag(tag) {
		return NotFoundError{Kind: "project tag", ID: tag}
	}
	return nil
}

func (s *Service) ReplaceProjectTags(token, projectID string, check func() error, tags []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeProject(token, "identity:update_project_tags", projectID); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	project, err := s.findProject(projectID)
	if err != nil {
		return nil, err
	}
	if project.Immutable() {
		return nil, immutableTagsError("update", project.ID)
	}
	stripped := make([]string, 0, len(tags))
	for _, tag := range tags {
		stripped = append(stripped, pythontext.TrimSpace(tag))
	}
	if insertsTagTwice(project, stripped) {
		if project.IsDomain {
			return nil, ErrUnexpected
		}
		return nil, projectConflict(project, nil)
	}
	if err := s.storeProjectTags(project, stripped); err != nil {
		return nil, err
	}
	return stripped, nil
}

// insertsTagTwice reports whether stripping made two new tags equal, which breaks
// the primary key of Keystone's tag table. A tag the project already has reuses
// its stored row.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/backends/sql_model.py#L118-L131
func insertsTagTwice(project domain.ProjectRecord, tags []string) bool {
	for i, tag := range tags {
		if slices.Contains(tags[:i], tag) && !project.HasTag(tag) {
			return true
		}
	}
	return false
}

func (s *Service) ClearProjectTags(token, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeProject(token, "identity:delete_project_tags", projectID); err != nil {
		return err
	}
	project, err := s.findProject(projectID)
	if err != nil {
		return err
	}
	if project.Immutable() {
		return immutableTagsError("update", project.ID)
	}
	return s.storeProjectTags(project, []string{})
}

func (s *Service) AddProjectTag(token, projectID, tag string, checks ProjectTagChecks) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeProject(token, "identity:create_project_tag", projectID); err != nil {
		return err
	}
	if err := checks.Tag(); err != nil {
		return err
	}
	project, err := s.findProject(projectID)
	if err != nil {
		return err
	}
	if err := checks.List(append(slices.Clone(project.Tags), tag)); err != nil {
		return err
	}
	if project.Immutable() {
		return immutableTagsError("create", project.ID)
	}
	return s.storeProjectTags(project, append(slices.Clone(project.Tags), pythontext.TrimSpace(tag)))
}

func (s *Service) RemoveProjectTag(token, projectID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeProject(token, "identity:delete_project_tag", projectID); err != nil {
		return err
	}
	project, err := s.findProject(projectID)
	if err != nil {
		return err
	}
	if project.Immutable() {
		return immutableTagsError("delete", project.ID)
	}
	index := slices.Index(project.Tags, tag)
	if index < 0 {
		return NotFoundError{Kind: "project tag", ID: tag}
	}
	return s.storeProjectTags(project, slices.Delete(slices.Clone(project.Tags), index, index+1))
}

func (s *Service) authorizeProject(token, action, projectID string) error {
	current, err := s.session(token)
	if err != nil {
		return err
	}
	return s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"project_id": projectID},
		Target:     s.projectTarget(projectID),
	})
}

func (s *Service) findProject(projectID string) (domain.ProjectRecord, error) {
	project, found := s.resources.GetProject(projectID)
	if !found {
		return domain.ProjectRecord{}, NotFoundError{Kind: "project", ID: projectID}
	}
	return project, nil
}

func (s *Service) storeProjectTags(project domain.ProjectRecord, tags []string) error {
	values := make([]any, 0, len(tags))
	var stored []string
	for _, tag := range tags {
		if !slices.Contains(stored, tag) {
			stored = append(stored, tag)
			values = append(values, tag)
		}
	}
	_, err := s.updateProject(project, map[string]any{"tags": values})
	return err
}

func immutableTagsError(verb, projectID string) error {
	return RefusedError{Message: "Cannot " + verb + " project tags for " + projectID + ", project is immutable. " +
		"Set \"immutable\" option to false before creating project tags."}
}
