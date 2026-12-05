package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateTrust(record domain.TrustRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if slices.ContainsFunc(r.trusts, func(t domain.TrustRecord) bool {
		return t.ID == record.ID || t.Duplicates(record)
	}) {
		return false
	}
	r.trusts = append(r.trusts, record.Clone())
	return true
}

func (r *Resources) GetTrust(id string) (domain.TrustRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.trusts, func(t domain.TrustRecord) bool { return t.ID == id })
	if !found {
		return domain.TrustRecord{}, false
	}
	return r.trusts[i].Clone(), true
}

func (r *Resources) ListTrusts() []domain.TrustRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	return cloneAll(r.trusts, domain.TrustRecord.Clone)
}

func (r *Resources) UpdateTrust(record domain.TrustRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, found := find(r.trusts, func(t domain.TrustRecord) bool { return t.ID == record.ID })
	if !found {
		return false
	}
	r.trusts[i] = record.Clone()
	return true
}

func (r *Resources) DeleteTrust(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.trusts)
	r.trusts = slices.DeleteFunc(r.trusts, func(t domain.TrustRecord) bool { return t.ID == id })
	return len(r.trusts) != before
}
