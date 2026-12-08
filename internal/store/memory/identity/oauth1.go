package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateOAuth1RequestToken(record domain.OAuth1RequestToken) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.ContainsFunc(r.consumers, func(consumer domain.Consumer) bool { return consumer.ID == record.ConsumerID }) {
		return false
	}
	if slices.ContainsFunc(r.oauth1Requests, func(token domain.OAuth1RequestToken) bool { return token.ID == record.ID }) {
		return false
	}
	r.oauth1Requests = append(r.oauth1Requests, record.Clone())
	return true
}

func (r *Resources) GetOAuth1RequestToken(id string) (domain.OAuth1RequestToken, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, token := range r.oauth1Requests {
		if token.ID == id {
			return token.Clone(), true
		}
	}
	return domain.OAuth1RequestToken{}, false
}

func (r *Resources) UpdateOAuth1RequestToken(record domain.OAuth1RequestToken) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, token := range r.oauth1Requests {
		if token.ID == record.ID {
			token.UserID, token.Verifier, token.RoleIDs = record.UserID, record.Verifier, record.RoleIDs
			r.oauth1Requests[i] = token.Clone()
			return true
		}
	}
	return false
}

// ExchangeOAuth1RequestToken publishes access credentials and consumes their
// request credentials under the same lock, so only one concurrent exchange wins.
func (r *Resources) ExchangeOAuth1RequestToken(
	requestID string, access domain.OAuth1AccessToken,
) (domain.OAuth1AccessToken, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.oauth1Requests, func(token domain.OAuth1RequestToken) bool {
		return token.ID == requestID
	})
	if index < 0 || slices.ContainsFunc(r.oauth1Access, func(token domain.OAuth1AccessToken) bool {
		return token.ID == access.ID
	}) {
		return domain.OAuth1AccessToken{}, false
	}
	request := r.oauth1Requests[index]
	access.ConsumerID, access.ProjectID, access.UserID = request.ConsumerID, request.ProjectID, request.UserID
	access.RoleIDs = slices.Clone(request.RoleIDs)
	r.oauth1Access = append(r.oauth1Access, access.Clone())
	r.oauth1Requests = slices.Delete(r.oauth1Requests, index, index+1)
	return access.Clone(), true
}

func (r *Resources) GetOAuth1AccessToken(id string) (domain.OAuth1AccessToken, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, token := range r.oauth1Access {
		if token.ID == id {
			return token.Clone(), true
		}
	}
	return domain.OAuth1AccessToken{}, false
}

func (r *Resources) ListOAuth1AccessTokens(userID string) []domain.OAuth1AccessToken {
	r.mu.Lock()
	defer r.mu.Unlock()
	tokens := []domain.OAuth1AccessToken{}
	for _, token := range r.oauth1Access {
		if token.UserID == userID {
			tokens = append(tokens, token.Clone())
		}
	}
	return tokens
}

func (r *Resources) DeleteOAuth1AccessToken(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.oauth1Access, func(token domain.OAuth1AccessToken) bool { return token.ID == id })
	if index < 0 {
		return false
	}
	r.oauth1Access = slices.Delete(r.oauth1Access, index, index+1)
	return true
}
