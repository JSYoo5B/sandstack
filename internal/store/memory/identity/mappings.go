package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateMapping(record domain.Mapping) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.mappings, func(existing domain.Mapping) bool { return existing.ID == record.ID }) {
		return false
	}
	r.mappings = append(r.mappings, record.Clone())
	return true
}

func (r *Resources) GetMapping(id string) (domain.Mapping, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.mappings {
		if record.ID == id {
			return record.Clone(), true
		}
	}
	return domain.Mapping{}, false
}

func (r *Resources) ListMappings() []domain.Mapping {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAll(r.mappings, domain.Mapping.Clone)
}

func (r *Resources) UpdateMapping(record domain.Mapping) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.mappings {
		if existing.ID == record.ID {
			r.mappings[i] = record.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteMapping(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.mappings, func(record domain.Mapping) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.mappings = slices.Delete(r.mappings, index, index+1)
	return true
}
