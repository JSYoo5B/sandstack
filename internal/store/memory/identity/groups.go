package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateGroup(record domain.GroupRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := find(r.groups, func(g domain.GroupRecord) bool {
		return g.ID == record.ID || (g.DomainID == record.DomainID && g.Name == record.Name)
	}); exists {
		return false
	}
	r.groups = append(r.groups, record.Clone())
	return true
}

func (r *Resources) GetGroup(id string) (domain.GroupRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.groupIndex(id)
	if !found {
		return domain.GroupRecord{}, false
	}
	return r.groups[i].Clone(), true
}

func (r *Resources) FindGroup(domainID, name string) (domain.GroupRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.groups, func(g domain.GroupRecord) bool { return g.DomainID == domainID && g.Name == name })
	if !found {
		return domain.GroupRecord{}, false
	}
	return r.groups[i].Clone(), true
}

func (r *Resources) ListGroups() []domain.GroupRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	return cloneAll(r.groups, domain.GroupRecord.Clone)
}

func (r *Resources) UpdateGroup(record domain.GroupRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.groupIndex(record.ID)
	if !found {
		return false
	}
	if slices.ContainsFunc(r.groups, func(g domain.GroupRecord) bool {
		return g.ID != record.ID && g.DomainID == record.DomainID && g.Name == record.Name
	}) {
		return false
	}
	r.groups[i] = record.Clone()
	return true
}

func (r *Resources) DeleteGroup(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.groupIndex(id); !found {
		return false
	}
	r.deleteGroup(id)
	return true
}

func (r *Resources) AddGroupMember(groupID, userID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	membership := domain.Membership{GroupID: groupID, UserID: userID}
	if slices.Contains(r.memberships, membership) {
		return false
	}
	if _, found := r.groupIndex(groupID); !found {
		return false
	}
	if _, found := r.userIndex(userID); !found {
		return false
	}
	r.memberships = append(r.memberships, membership)
	return true
}

func (r *Resources) RemoveGroupMember(groupID, userID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.memberships)
	r.memberships = slices.DeleteFunc(r.memberships, func(m domain.Membership) bool {
		return m == domain.Membership{GroupID: groupID, UserID: userID}
	})
	return len(r.memberships) != before
}

func (r *Resources) IsGroupMember(groupID, userID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Contains(r.memberships, domain.Membership{GroupID: groupID, UserID: userID})
}

func (r *Resources) ListGroupMembers(groupID string) []domain.UserRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	var members []domain.UserRecord
	for _, membership := range r.memberships {
		if membership.GroupID != groupID {
			continue
		}
		if i, found := r.userIndex(membership.UserID); found {
			members = append(members, r.users[i].Clone())
		}
	}
	return members
}

func (r *Resources) ListUserGroups(userID string) []domain.GroupRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	var groups []domain.GroupRecord
	for _, membership := range r.memberships {
		if membership.UserID != userID {
			continue
		}
		if i, found := r.groupIndex(membership.GroupID); found {
			groups = append(groups, r.groups[i].Clone())
		}
	}
	return groups
}

func (r *Resources) groupIndex(id string) (int, bool) {
	return find(r.groups, func(g domain.GroupRecord) bool { return g.ID == id })
}

func (r *Resources) deleteGroup(id string) {
	r.groups = slices.DeleteFunc(r.groups, func(g domain.GroupRecord) bool { return g.ID == id })
	r.memberships = slices.DeleteFunc(r.memberships, func(m domain.Membership) bool { return m.GroupID == id })
	r.expiringMemberships = slices.DeleteFunc(r.expiringMemberships, func(m domain.ExpiringMembership) bool {
		return m.GroupID == id
	})
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool {
		return a.ActorKind == domain.ActorGroup && a.ActorID == id && !a.System()
	})
}
