package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateConsumer(record domain.Consumer) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.consumers, func(existing domain.Consumer) bool { return existing.ID == record.ID }) {
		return false
	}
	r.consumers = append(r.consumers, record.Clone())
	return true
}

func (r *Resources) GetConsumer(id string) (domain.Consumer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.consumers {
		if record.ID == id {
			return record.Clone(), true
		}
	}
	return domain.Consumer{}, false
}

func (r *Resources) ListConsumers() []domain.Consumer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAll(r.consumers, domain.Consumer.Clone)
}

func (r *Resources) UpdateConsumer(record domain.Consumer) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.consumers {
		if existing.ID == record.ID {
			// The SQL driver only assigns description and extras on update.
			existing.Description = record.Description
			existing.Extra = record.Extra
			r.consumers[i] = existing.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteConsumer(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.consumers, func(record domain.Consumer) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.oauth1Requests = slices.DeleteFunc(r.oauth1Requests, func(token domain.OAuth1RequestToken) bool {
		return token.ConsumerID == id
	})
	r.oauth1Access = slices.DeleteFunc(r.oauth1Access, func(token domain.OAuth1AccessToken) bool {
		return token.ConsumerID == id
	})
	r.consumers = slices.Delete(r.consumers, index, index+1)
	return true
}
