package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateRole(record domain.RoleRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := find(r.roles, func(role domain.RoleRecord) bool {
		return role.ID == record.ID || (role.DomainID == record.DomainID && role.Name == record.Name)
	}); exists {
		return false
	}
	r.roles = append(r.roles, record.Clone())
	return true
}

func (r *Resources) GetRole(id string) (domain.RoleRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.roleIndex(id)
	if !found {
		return domain.RoleRecord{}, false
	}
	return r.roles[i].Clone(), true
}

func (r *Resources) FindRole(domainID, name string) (domain.RoleRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.roles, func(role domain.RoleRecord) bool { return role.DomainID == domainID && role.Name == name })
	if !found {
		return domain.RoleRecord{}, false
	}
	return r.roles[i].Clone(), true
}

func (r *Resources) ListRoles() []domain.RoleRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	return cloneAll(r.roles, domain.RoleRecord.Clone)
}

func (r *Resources) UpdateRole(record domain.RoleRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.roleIndex(record.ID)
	if !found {
		return false
	}
	if slices.ContainsFunc(r.roles, func(role domain.RoleRecord) bool {
		return role.ID != record.ID && role.DomainID == record.DomainID && role.Name == record.Name
	}) {
		return false
	}
	r.roles[i] = record.Clone()
	return true
}

func (r *Resources) DeleteRole(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.roleIndex(id); !found {
		return false
	}
	r.roles = slices.DeleteFunc(r.roles, func(role domain.RoleRecord) bool { return role.ID == id })
	r.implications = slices.DeleteFunc(r.implications, func(i domain.ImpliedRole) bool {
		return i.PriorRoleID == id || i.ImpliedRoleID == id
	})
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool { return a.RoleID == id })
	return true
}

func (r *Resources) CreateImpliedRole(implication domain.ImpliedRole) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if slices.Contains(r.implications, implication) {
		return false
	}
	if _, found := r.roleIndex(implication.PriorRoleID); !found {
		return false
	}
	if _, found := r.roleIndex(implication.ImpliedRoleID); !found {
		return false
	}
	r.implications = append(r.implications, implication)
	return true
}

func (r *Resources) HasImpliedRole(implication domain.ImpliedRole) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Contains(r.implications, implication)
}

func (r *Resources) DeleteImpliedRole(implication domain.ImpliedRole) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.implications)
	r.implications = slices.DeleteFunc(r.implications, func(i domain.ImpliedRole) bool { return i == implication })
	return len(r.implications) != before
}

func (r *Resources) ListImpliedRoles(priorRoleID string) []domain.ImpliedRole {
	r.mu.Lock()
	defer r.mu.Unlock()

	var implications []domain.ImpliedRole
	for _, implication := range r.implications {
		if implication.PriorRoleID == priorRoleID {
			implications = append(implications, implication)
		}
	}
	return implications
}

func (r *Resources) ListRoleInferences() []domain.ImpliedRole {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.implications)
}

func (r *Resources) roleIndex(id string) (int, bool) {
	return find(r.roles, func(role domain.RoleRecord) bool { return role.ID == id })
}
