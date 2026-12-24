package identity

import (
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) AddRevocationEvent(event domain.RevocationEvent, pruneBefore time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.revocations = append(r.revocations, event.Clone())
	r.revocations = slices.DeleteFunc(r.revocations, func(event domain.RevocationEvent) bool {
		return event.RevokedAt.Before(pruneBefore)
	})
}

func (r *Resources) ListRevocationEvents(since *time.Time) []domain.RevocationEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := make([]domain.RevocationEvent, 0, len(r.revocations))
	for _, event := range r.revocations {
		if since == nil || event.RevokedAt.After(*since) {
			events = append(events, event.Clone())
		}
	}
	slices.SortStableFunc(events, func(a, b domain.RevocationEvent) int { return a.RevokedAt.Compare(b.RevokedAt) })
	return events
}

func (r *Resources) RevocationEventsFrom(issued time.Time) []domain.RevocationEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var events []domain.RevocationEvent
	for i := len(r.revocations) - 1; i >= 0 && !r.revocations[i].RevokedAt.Before(issued); i-- {
		if !r.revocations[i].IssuedBefore.Before(issued) {
			events = append(events, r.revocations[i].Clone())
		}
	}
	return events
}
