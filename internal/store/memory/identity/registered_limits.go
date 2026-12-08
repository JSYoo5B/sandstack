package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// CreateRegisteredLimits validates the entire batch before publishing any item.
func (r *Resources) CreateRegisteredLimits(records []domain.RegisteredLimit) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	pending := make([]domain.RegisteredLimit, 0, len(records))
	for _, record := range records {
		if !r.registeredLimitReferencesExist(record) {
			return false
		}
		for _, existing := range r.registeredLimits {
			if existing.ID == record.ID || existing.SameResource(record) {
				return false
			}
		}
		for _, existing := range pending {
			if existing.ID == record.ID || existing.SameResource(record) {
				return false
			}
		}
		pending = append(pending, record.Clone())
	}
	r.registeredLimits = append(r.registeredLimits, pending...)
	return true
}

func (r *Resources) registeredLimitReferencesExist(record domain.RegisteredLimit) bool {
	if _, found := r.catalog.services.index(record.ServiceID); !found {
		return false
	}
	if record.RegionID != nil {
		_, found := r.catalog.regions.index(*record.RegionID)
		return found
	}
	return true
}

func (r *Resources) GetRegisteredLimit(id string) (domain.RegisteredLimit, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.registeredLimits {
		if record.ID == id {
			return record.Clone(), true
		}
	}
	return domain.RegisteredLimit{}, false
}

func (r *Resources) ListRegisteredLimits() []domain.RegisteredLimit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAll(r.registeredLimits, domain.RegisteredLimit.Clone)
}

func (r *Resources) UpdateRegisteredLimit(record domain.RegisteredLimit) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.limits, func(limit domain.Limit) bool { return limit.RegisteredLimitID == record.ID }) {
		return false
	}
	if !r.registeredLimitReferencesExist(record) {
		return false
	}
	index := -1
	for i, existing := range r.registeredLimits {
		if existing.ID == record.ID {
			index = i
		} else if existing.SameResource(record) {
			return false
		}
	}
	if index < 0 {
		return false
	}
	r.registeredLimits[index] = record.Clone()
	return true
}

func (r *Resources) DeleteRegisteredLimit(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.limits, func(limit domain.Limit) bool { return limit.RegisteredLimitID == id }) {
		return false
	}
	index := slices.IndexFunc(r.registeredLimits, func(record domain.RegisteredLimit) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.registeredLimits = slices.Delete(r.registeredLimits, index, index+1)
	return true
}
