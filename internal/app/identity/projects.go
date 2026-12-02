package identity

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type ProjectFilter struct {
	DomainIDs []string
	Enabled   []string
	Names     []string
}

func (s *Service) ListTokenProjects(token string) ([]domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	return s.projectsForUser(current.userID), nil
}

func (s *Service) ListUserProjects(token, userID string, filter ProjectFilter) ([]domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if userID != current.userID {
		return nil, ErrForbidden
	}
	projects := s.projectsForUser(userID)
	return slices.DeleteFunc(projects, func(project domain.Project) bool {
		return !filter.matches(project)
	}), nil
}

func (s *Service) projectsForUser(userID string) []domain.Project {
	projects := make([]domain.Project, 0, 1)
	for _, candidate := range s.accounts {
		if candidate.fixture.User.ID == userID {
			projects = append(projects, candidate.fixture.Project)
		}
	}
	return projects
}

func (s *Service) GetProject(token, projectID string) (domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.Project{}, err
	}
	project, found := s.projectByID(current.projectID)
	if !found || projectID != project.ID {
		return domain.Project{}, ErrForbidden
	}
	return project, nil
}

func (s *Service) ListTokenDomains(token string) ([]domain.Domain, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.session(token); err != nil {
		return nil, err
	}
	return []domain.Domain{}, nil
}

func (s *Service) GetDomain(token, domainID string) (domain.Domain, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.Domain{}, err
	}
	project, found := s.projectByID(current.projectID)
	if !found || domainID != project.Domain.ID {
		return domain.Domain{}, ErrForbidden
	}
	return project.Domain, nil
}

// HasProject reports whether a configured fixture defines this project.
func (s *Service) HasProject(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.projectByID(projectID)
	return found
}

func (s *Service) projectByID(projectID string) (domain.Project, bool) {
	for _, candidate := range s.accounts {
		if candidate.fixture.Project.ID == projectID {
			return candidate.fixture.Project, true
		}
	}
	return domain.Project{}, false
}

func (f ProjectFilter) matches(project domain.Project) bool {
	for _, domainID := range f.DomainIDs {
		if domainID != project.Domain.ID {
			return false
		}
	}
	for _, name := range f.Names {
		if name != project.Name {
			return false
		}
	}
	for _, enabled := range f.Enabled {
		if falseString(enabled) {
			return false
		}
	}
	return true
}

func falseString(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "f", "false", "n", "no", "off":
		return true
	}
	return false
}
