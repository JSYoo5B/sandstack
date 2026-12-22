package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateUser(record domain.UserRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := find(r.users, func(u domain.UserRecord) bool {
		return u.ID == record.ID ||
			(!u.Shadow && !record.Shadow && u.DomainID == record.DomainID && u.Name == record.Name)
	}); exists {
		return false
	}
	record.Federated = nil
	r.users = append(r.users, record.Clone())
	return true
}

func (r *Resources) GetUser(id string) (domain.UserRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := r.userIndex(id)
	if !found {
		return domain.UserRecord{}, false
	}
	return r.users[i].Clone(), true
}

func (r *Resources) FindUser(domainID, name string) (domain.UserRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.users, func(u domain.UserRecord) bool { return !u.Shadow && u.DomainID == domainID && u.Name == name })
	if !found {
		return domain.UserRecord{}, false
	}
	return r.users[i].Clone(), true
}

func (r *Resources) ListUsers() []domain.UserRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	return cloneAll(r.users, domain.UserRecord.Clone)
}

func (r *Resources) UpdateUser(record domain.UserRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.updateUser(record)
}

func (r *Resources) updateUser(record domain.UserRecord) bool {
	record.Federated = nil

	i, found := r.userIndex(record.ID)
	if !found {
		return false
	}
	if slices.ContainsFunc(r.users, func(u domain.UserRecord) bool {
		return u.ID != record.ID && !u.Shadow && !record.Shadow &&
			u.DomainID == record.DomainID && u.Name == record.Name
	}) {
		return false
	}
	r.users[i] = record.Clone()
	return true
}

func (r *Resources) DeleteUser(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.userIndex(id); !found {
		return false
	}
	r.deleteUser(id)
	return true
}

func (r *Resources) userIndex(id string) (int, bool) {
	return find(r.users, func(u domain.UserRecord) bool { return u.ID == id })
}

func (r *Resources) deleteUser(id string) {
	r.userFederated = slices.DeleteFunc(r.userFederated, func(row domain.UserFederatedAssociation) bool {
		return row.UserID == id
	})
	r.users = slices.DeleteFunc(r.users, func(u domain.UserRecord) bool { return u.ID == id })
	r.expiringMemberships = slices.DeleteFunc(r.expiringMemberships, func(m domain.ExpiringMembership) bool {
		return m.UserID == id
	})
	r.memberships = slices.DeleteFunc(r.memberships, func(m domain.Membership) bool { return m.UserID == id })
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool {
		return a.ActorKind == domain.ActorUser && a.ActorID == id && !a.System()
	})
}
