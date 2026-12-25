package identity

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ProjectListFilters     = []string{"domain_id", "enabled", "name", "parent_id", "is_domain"}
	UserProjectListFilters = []string{"domain_id", "enabled", "name"}
	ProjectTagFilters      = []string{"tags", "tags-any", "not-tags", "not-tags-any"}

	projectColumnLengths = map[string]int{
		"id": maxColumnLength, "name": maxColumnLength, "domain_id": maxColumnLength, "parent_id": maxColumnLength,
	}
	projectColumns = []string{"id", "name", "domain_id", "description", "enabled", "parent_id", "is_domain", "tags"}
)

type ProjectListQuery struct {
	Filters ListFilters
	Tags    map[string]string
	Page    PageRequest
}

func (s *Service) ListProjects(token string, query ProjectListQuery) ([]domain.ProjectRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:       "identity:list_projects",
		Filters:      query.Filters.Policy,
		DomainTarget: true,
	}); err != nil {
		return nil, ListPage{}, err
	}
	filters := query.Filters
	if !filters.has("is_domain") {
		filters = filters.with(ListFilter{Name: "is_domain", Value: "0", Comparator: comparatorEquals})
	}
	limit, err := parseListLimit(query.Page.Limit)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.checkProjectMarker(query.Page.Marker); err != nil {
		return nil, ListPage{}, err
	}
	all := s.resources.ListProjects()
	projects, remaining := storageFilter(all, filters)
	projects, page := driverPage(projects, projectID, query.Page.Marker, limit)
	if len(query.Tags) > 0 {
		tagged := tagFilteredIDs(all, query.Tags)
		projects = slices.DeleteFunc(projects, func(project domain.ProjectRecord) bool {
			return !slices.Contains(tagged, project.ID)
		})
	}
	if current.domain != nil {
		projects = slices.DeleteFunc(projects, func(project domain.ProjectRecord) bool {
			return project.DomainID != current.domain.ID
		})
	}
	if projects, err = filterByController(projects, remaining.Filters, ProjectTarget); err != nil {
		return nil, ListPage{}, err
	}
	return projects, page, nil
}

func projectID(project domain.ProjectRecord) string { return project.ID }

func storageFilter(projects []domain.ProjectRecord, filters ListFilters) ([]domain.ProjectRecord, ListFilters) {
	remaining := ListFilters{Policy: filters.Policy}
	var satisfied []ListFilter
	for _, filter := range filters.Filters {
		if slices.Contains(projectColumns, filter.Name) && filter.storageSatisfies() {
			satisfied = append(satisfied, filter)
			continue
		}
		remaining.Filters = append(remaining.Filters, filter)
	}
	matched := []domain.ProjectRecord{}
	for _, project := range projects {
		attributes := ProjectTarget(project)
		keep := true
		for _, filter := range satisfied {
			ok, possible := filter.matchStorage(attributes, projectColumnLengths)
			if !possible {
				return []domain.ProjectRecord{}, remaining
			}
			keep = keep && ok
		}
		if keep {
			matched = append(matched, project)
		}
	}
	return matched, remaining
}

func tagFilteredIDs(projects []domain.ProjectRecord, filters map[string]string) []string {
	var filtered []string
	_, hasTags := filters["tags"]
	if value, given := filters["tags"]; given {
		filtered = append(filtered, idsWithAllTags(projects, strings.Split(value, ","))...)
	}
	if value, given := filters["tags-any"]; given {
		anyIDs := idsWithAnyTag(projects, strings.Split(value, ","))
		if hasTags {
			anyIDs = intersect(anyIDs, filtered)
		}
		filtered = anyIDs
	}
	_, hasNotTags := filters["not-tags"]
	if value, given := filters["not-tags"]; given {
		filtered = withoutIDs(projects, filtered, idsWithAllTags(projects, strings.Split(value, ",")))
	}
	if value, given := filters["not-tags-any"]; given {
		blocked := idsWithAnyTag(projects, strings.Split(value, ","))
		if hasNotTags {
			filtered = append(filtered, blocked...)
		} else {
			filtered = withoutIDs(projects, filtered, blocked)
		}
	}
	return filtered
}

func idsWithAllTags(projects []domain.ProjectRecord, tags []string) []string {
	var ids []string
	for _, project := range projects {
		for _, tag := range project.Tags {
			if !slices.Contains(tags, tag) {
				continue
			}
			if !slices.ContainsFunc(tags, func(wanted string) bool { return !project.HasTag(wanted) }) {
				ids = append(ids, project.ID)
			}
		}
	}
	return ids
}

func idsWithAnyTag(projects []domain.ProjectRecord, tags []string) []string {
	var ids []string
	for _, project := range projects {
		for _, tag := range project.Tags {
			if slices.Contains(tags, tag) {
				ids = append(ids, project.ID)
			}
		}
	}
	return ids
}

func withoutIDs(projects []domain.ProjectRecord, filtered, blocked []string) []string {
	var valid []string
	for _, project := range projects {
		if !slices.Contains(blocked, project.ID) {
			valid = append(valid, project.ID)
		}
	}
	if len(filtered) > 0 {
		valid = intersect(valid, filtered)
	}
	return valid
}

func intersect(left, right []string) []string {
	var both []string
	for _, id := range left {
		if slices.Contains(right, id) && !slices.Contains(both, id) {
			both = append(both, id)
		}
	}
	return both
}
