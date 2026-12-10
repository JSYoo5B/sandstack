package network

import (
	"reflect"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// WithClock sets the clock that stamps standard attributes and restores the
// fixtures with its current time.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
	s.restoreFixtures()
	s.captureFixtureAttributes()
	return s
}

func (s *Service) timestamp() time.Time {
	if s.now == nil {
		return time.Time{}
	}
	return s.now().UTC().Truncate(time.Second)
}

func (s *Service) newStandardAttributes(revision int) domain.StandardAttributes {
	s.standardAttrIDs++
	now := s.timestamp()
	return domain.StandardAttributes{
		StandardAttrID: s.standardAttrIDs, CreatedAt: now, UpdatedAt: now, RevisionNumber: revision,
	}
}

func (s *Service) revise(attributes *domain.StandardAttributes) {
	attributes.Revise(s.timestamp())
}

func (s *Service) reviseIfChanged(before, after any, attributes *domain.StandardAttributes) {
	if !reflect.DeepEqual(before, after) {
		s.revise(attributes)
	}
}
