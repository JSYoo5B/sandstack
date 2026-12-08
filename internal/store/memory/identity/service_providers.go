package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateServiceProvider(record domain.ServiceProvider) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.serviceProviders, func(p domain.ServiceProvider) bool { return p.ID == record.ID }) {
		return false
	}
	r.serviceProviders = append(r.serviceProviders, record.Clone())
	return true
}

func (r *Resources) GetServiceProvider(id string) (domain.ServiceProvider, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.serviceProviders {
		if record.ID == id {
			return record.Clone(), true
		}
	}
	return domain.ServiceProvider{}, false
}

func (r *Resources) ListServiceProviders() []domain.ServiceProvider {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAll(r.serviceProviders, domain.ServiceProvider.Clone)
}

func (r *Resources) UpdateServiceProvider(record domain.ServiceProvider) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.serviceProviders {
		if existing.ID == record.ID {
			r.serviceProviders[i] = record.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteServiceProvider(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.serviceProviders, func(record domain.ServiceProvider) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.serviceProviders = slices.Delete(r.serviceProviders, index, index+1)
	return true
}
