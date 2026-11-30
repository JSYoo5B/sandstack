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
