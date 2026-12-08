package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

func (r *Resources) GetDomainConfig(domainID string) domain.DomainConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.domainConfigs[domainID].Clone()
}

func (r *Resources) SetDomainConfig(domainID string, config domain.DomainConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(config) == 0 {
		delete(r.domainConfigs, domainID)
		return
	}
	if r.domainConfigs == nil {
		r.domainConfigs = make(map[string]domain.DomainConfig)
	}
	r.domainConfigs[domainID] = config.Clone()
}
