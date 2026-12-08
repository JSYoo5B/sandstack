package identity

import (
	"errors"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

const revocationExpirationBuffer = 30 * time.Minute

// emitRevocation records a source-specific event while the caller holds s.mu.
// It does not infer events from token-store invalidation or deliver notifications.
func (s *Service) emitRevocation(event domain.RevocationEvent) {
	event = event.Clone()
	now := s.now().UTC()
	if event.RevokedAt.IsZero() {
		event.RevokedAt = now.Truncate(time.Second)
	}
	if event.IssuedBefore.IsZero() {
		event.IssuedBefore = event.RevokedAt
	}
	event.DomainScopeID = nil
	if event.DomainID != nil && *event.DomainID != "" && event.ExpiresAt != nil {
		event.DomainScopeID = event.DomainID
		event.DomainID = nil
	}
	if event.ExpiresAt != nil {
		expires := event.ExpiresAt.UTC().Truncate(time.Second)
		event.ExpiresAt = &expires
	}
	s.resources.AddRevocationEvent(event, now.Add(-s.ttl-revocationExpirationBuffer))
}

func (s *Service) ListRevocationEvents(
	caller string, readSince func() (string, error),
) ([]domain.RevocationEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.session(caller)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:list_revoke_events"}); err != nil {
		return nil, err
	}
	raw, err := readSince()
	if err != nil {
		return nil, err
	}
	var since *time.Time
	if raw != "" {
		parsed, err := isotime.Parse(raw)
		if errors.Is(err, isotime.ErrUTCOverflow) {
			return nil, ErrUnexpected
		}
		if err != nil {
			return nil, ValidationError{Message: "invalidate date format " + raw}
		}
		parsed = parsed.UTC().Truncate(time.Microsecond)
		since = &parsed
	}
	return s.resources.ListRevocationEvents(since), nil
}
