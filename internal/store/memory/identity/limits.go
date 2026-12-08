package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateLimits(records []domain.Limit) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := make([]domain.Limit, 0, len(records))
	for _, record := range records {
		if !slices.ContainsFunc(r.registeredLimits, func(registration domain.RegisteredLimit) bool {
			return registration.ID == record.RegisteredLimitID
		}) {
			return false
		}
		for _, existing := range r.limits {
			if existing.ID == record.ID || record.SameOwner(existing) {
				return false
			}
		}
		for _, existing := range pending {
			if existing.ID == record.ID || record.SameOwner(existing) {
				return false
			}
		}
		pending = append(pending, record.Clone())
	}
	r.limits = append(r.limits, pending...)
	return true
}

func (r *Resources) GetLimit(id string) (domain.Limit, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.limits {
		if record.ID == id {
			return record.Clone(), true
		}
	}
	return domain.Limit{}, false
}

func (r *Resources) ListLimits() []domain.Limit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAll(r.limits, domain.Limit.Clone)
}

func (r *Resources) UpdateLimit(record domain.Limit) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.limits {
		if existing.ID == record.ID {
			r.limits[i] = record.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteLimit(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.limits, func(record domain.Limit) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.limits = slices.Delete(r.limits, index, index+1)
	return true
}
