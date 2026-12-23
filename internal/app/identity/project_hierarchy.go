package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type ProjectView struct {
	ParentsAsList bool
	ParentsAsIDs  bool
	SubtreeAsList bool
	SubtreeAsIDs  bool
	IncludeLimits bool
}

type ProjectDetail struct {
	Project    domain.ProjectRecord
	View       ProjectView
	Parents    []domain.ProjectRecord
	Subtree    []domain.ProjectRecord
	ParentIDs  map[string]any
	SubtreeIDs map[string]any
	Limits     map[string][]domain.Limit
}

func (s *Service) GetProjectDetail(token, projectID string, view ProjectView) (ProjectDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return ProjectDetail{}, err
	}
	project, err := s.readProjectAs(current, "identity:get_project", projectID)
	if err != nil {
		return ProjectDetail{}, err
	}
	if view.ParentsAsList && view.ParentsAsIDs {
		return ProjectDetail{}, ValidationError{
			Message: "Cannot use parents_as_list and parents_as_ids query params at the same time.",
		}
	}
	if view.SubtreeAsList && view.SubtreeAsIDs {
		return ProjectDetail{}, ValidationError{
			Message: "Cannot use subtree_as_list and subtree_as_ids query params at the same time.",
		}
	}
	detail := ProjectDetail{Project: project, View: view}
	parents := s.resources.ListProjectParents(project.ID)
	subtree := s.resources.ListProjectSubtree(project.ID)
	switch {
	case view.ParentsAsList:
		detail.Parents = s.visibleProjects(current.user.ID, parents)
	case view.ParentsAsIDs:
		detail.ParentIDs = parentIDTree(project, parents)
	}
	switch {
	case view.SubtreeAsList:
		detail.Subtree = s.visibleProjects(current.user.ID, subtree)
	case view.SubtreeAsIDs:
		detail.SubtreeIDs = subtreeIDTree(project.ID, subtree)
	}
	if view.IncludeLimits {
		detail.Limits = s.limitsByProject()
	}
	return detail, nil
}

func (s *Service) limitsByProject() map[string][]domain.Limit {
	limits := map[string][]domain.Limit{}
	for _, limit := range s.resources.ListLimits() {
		if limit.ProjectID != nil {
			limits[*limit.ProjectID] = append(limits[*limit.ProjectID], limit)
		}
	}
	return limits
}

func (s *Service) visibleProjects(userID string, projects []domain.ProjectRecord) []domain.ProjectRecord {
	assigned := s.assignmentGraph().ProjectIDsForUser(userID)
	visible := []domain.ProjectRecord{}
	for _, project := range projects {
		if slices.Contains(assigned, project.ID) {
			visible = append(visible, project)
		}
	}
	return visible
}

func parentIDTree(project domain.ProjectRecord, parents []domain.ProjectRecord) map[string]any {
	if project.ParentID == "" {
		return nil
	}
	for _, parent := range parents {
		if parent.ID == project.ParentID {
			return map[string]any{parent.ID: nilIfNoMap(parentIDTree(parent, parents))}
		}
	}
	return map[string]any{project.ParentID: nil}
}

func subtreeIDTree(projectID string, subtree []domain.ProjectRecord) map[string]any {
	var tree map[string]any
	for _, child := range subtree {
		if child.ParentID != projectID {
			continue
		}
		if tree == nil {
			tree = map[string]any{}
		}
		tree[child.ID] = nilIfNoMap(subtreeIDTree(child.ID, subtree))
	}
	return tree
}

func nilIfNoMap(tree map[string]any) any {
	if tree == nil {
		return nil
	}
	return tree
}
