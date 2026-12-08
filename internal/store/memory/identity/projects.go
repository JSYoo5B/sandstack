package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateDomain(record domain.DomainRecord) bool {
	return r.CreateProject(record.Project())
}

func (r *Resources) GetDomain(id string) (domain.DomainRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.domainIndex(id)
	if !found {
		return domain.DomainRecord{}, false
	}
	return r.projects[i].Domain(), true
}

func (r *Resources) FindDomain(name string) (domain.DomainRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.projects, func(p domain.ProjectRecord) bool { return p.IsDomain && p.Name == name })
	if !found {
		return domain.DomainRecord{}, false
	}
	return r.projects[i].Domain(), true
}

func (r *Resources) ListDomains() []domain.DomainRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	var domains []domain.DomainRecord
	for _, project := range r.projects {
		if project.IsDomain {
			domains = append(domains, project.Domain())
		}
	}
	return domains
}

func (r *Resources) UpdateDomain(record domain.DomainRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.domainIndex(record.ID); !found {
		return false
	}
	return r.updateProject(record.Project())
}

func (r *Resources) DeleteDomain(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.domainIndex(id); !found {
		return false
	}
	r.deleteDomain(id)
	return true
}

func (r *Resources) CreateProject(record domain.ProjectRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := find(r.projects, func(p domain.ProjectRecord) bool {
		return p.ID == record.ID || (p.DomainID == record.DomainID && p.Name == record.Name)
	}); exists {
		return false
	}
	r.projects = append(r.projects, record.Clone())
	return true
}

func (r *Resources) GetProject(id string) (domain.ProjectRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.projectIndex(id)
	if !found {
		return domain.ProjectRecord{}, false
	}
	return r.projects[i].Clone(), true
}

func (r *Resources) FindProject(domainID, name string) (domain.ProjectRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.projects, func(p domain.ProjectRecord) bool {
		return !p.IsDomain && p.DomainID == domainID && p.Name == name
	})
	if !found {
		return domain.ProjectRecord{}, false
	}
	return r.projects[i].Clone(), true
}

func (r *Resources) ListProjects() []domain.ProjectRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	return cloneAll(r.projects, domain.ProjectRecord.Clone)
}

func (r *Resources) ListProjectParents(id string) []domain.ProjectRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	var parents []domain.ProjectRecord
	examined := map[string]bool{}
	i, found := r.projectIndex(id)
	for found && r.projects[i].ParentID != "" && !examined[r.projects[i].ID] {
		examined[r.projects[i].ID] = true
		if i, found = r.projectIndex(r.projects[i].ParentID); found {
			parents = append(parents, r.projects[i].Clone())
		}
	}
	return parents
}

func (r *Resources) ListProjectSubtree(id string) []domain.ProjectRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	var subtree []domain.ProjectRecord
	for _, i := range r.subtreeIndexes(id) {
		subtree = append(subtree, r.projects[i].Clone())
	}
	return subtree
}

func (r *Resources) UpdateProject(record domain.ProjectRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.updateProject(record)
}

func (r *Resources) DeleteProject(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.projectIndex(id)
	if !found {
		return false
	}
	if r.projects[i].IsDomain {
		r.deleteDomain(id)
		return true
	}
	if slices.ContainsFunc(r.projects, func(p domain.ProjectRecord) bool { return p.ParentID == id }) {
		return false
	}
	r.deleteProject(id)
	return true
}

func (r *Resources) projectIndex(id string) (int, bool) {
	return find(r.projects, func(p domain.ProjectRecord) bool { return p.ID == id })
}

func (r *Resources) domainIndex(id string) (int, bool) {
	return find(r.projects, func(p domain.ProjectRecord) bool { return p.IsDomain && p.ID == id })
}

func (r *Resources) updateProject(record domain.ProjectRecord) bool {
	i, found := r.projectIndex(record.ID)
	if !found {
		return false
	}
	if slices.ContainsFunc(r.projects, func(p domain.ProjectRecord) bool {
		return p.ID != record.ID && p.DomainID == record.DomainID && p.Name == record.Name
	}) {
		return false
	}
	r.projects[i] = record.Clone()
	return true
}

func (r *Resources) subtreeIndexes(id string) []int {
	var subtree []int
	examined := map[string]bool{id: true}
	level := []string{id}
	for len(level) > 0 {
		var next []string
		for i, project := range r.projects {
			if slices.Contains(level, project.ParentID) && !examined[project.ID] {
				examined[project.ID] = true
				next = append(next, project.ID)
				subtree = append(subtree, i)
			}
		}
		level = next
	}
	return subtree
}

func (r *Resources) deleteProject(id string) {
	r.limits = slices.DeleteFunc(r.limits, func(limit domain.Limit) bool {
		return limit.ProjectID != nil && *limit.ProjectID == id
	})
	r.projects = slices.DeleteFunc(r.projects, func(p domain.ProjectRecord) bool { return p.ID == id })
	r.catalog.forgetProject(id)
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool {
		return a.TargetKind == domain.TargetProject && a.TargetID == id
	})
	for i := range r.users {
		if r.users[i].DefaultProjectID == id {
			r.users[i].DefaultProjectID = ""
		}
	}
}

func (r *Resources) deleteDomain(id string) {
	for _, provider := range slices.Clone(r.identityProviders) {
		if provider.DomainID == id {
			r.deleteIdentityProvider(provider.ID)
		}
	}
	delete(r.domainConfigs, id)
	var contained []string
	for _, project := range r.projects {
		if !project.IsDomain && project.DomainID == id {
			contained = append(contained, project.ID)
		}
	}
	for _, projectID := range slices.Backward(contained) {
		r.deleteProject(projectID)
	}
	for _, group := range slices.Clone(r.groups) {
		if group.DomainID == id {
			r.deleteGroup(group.ID)
		}
	}
	for _, user := range slices.Clone(r.users) {
		if user.DomainID == id {
			r.deleteUser(user.ID)
		}
	}
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool {
		return a.TargetKind == domain.TargetDomain && a.TargetID == id
	})
	r.deleteProject(id)
}
