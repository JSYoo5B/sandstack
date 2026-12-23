// Package share keeps the share fixtures that stand in for Manila.
package share

import (
	"errors"
	"slices"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/share"
)

var ErrShareNotFound = errors.New("share not found")

type Service struct {
	mu     sync.RWMutex
	shares map[string]domain.Share
}

func New() *Service {
	return &Service{shares: map[string]domain.Share{}}
}

// Put creates or replaces a share. A replaced share keeps its access rules.
func (s *Service) Put(share domain.Share) {
	s.mu.Lock()
	defer s.mu.Unlock()

	share = clone(share)
	share.AccessRules = s.shares[share.ID].AccessRules
	s.shares[share.ID] = share
}

func (s *Service) Get(shareID string) (domain.Share, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	share, ok := s.shares[shareID]
	if !ok {
		return domain.Share{}, ErrShareNotFound
	}
	return clone(share), nil
}

// Find returns the share as Manila shows it to a caller: the caller's project's
// shares, public shares, and every share to an administrator.
func (s *Service) Find(projectID string, admin bool, shareID string) (domain.Share, error) {
	share, err := s.Get(shareID)
	if err != nil || (!admin && !share.Public && share.ProjectID != projectID) {
		return domain.Share{}, ErrShareNotFound
	}
	return share, nil
}

func (s *Service) Delete(shareID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.shares[shareID]; !ok {
		return ErrShareNotFound
	}
	delete(s.shares, shareID)
	return nil
}

// Allow grants the client access unless it already has a rule, and reports the
// state of the client's rule.
func (s *Service) Allow(shareID string, rule domain.AccessRule) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	share, ok := s.shares[shareID]
	if !ok {
		return "", ErrShareNotFound
	}
	if index := ruleIndex(share, rule.Type, rule.To); index >= 0 {
		return share.AccessRules[index].State, nil
	}
	rule.State = share.AccessState
	share.AccessRules = append(slices.Clone(share.AccessRules), rule)
	s.shares[shareID] = share
	return rule.State, nil
}

// Deny removes the client's rule, if the share and the rule exist.
func (s *Service) Deny(shareID, accessType, accessTo string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	share, ok := s.shares[shareID]
	if !ok {
		return
	}
	if index := ruleIndex(share, accessType, accessTo); index >= 0 {
		share.AccessRules = slices.Delete(slices.Clone(share.AccessRules), index, index+1)
		s.shares[shareID] = share
	}
}

// Reset removes every share.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	clear(s.shares)
}

func ruleIndex(share domain.Share, accessType, accessTo string) int {
	return slices.IndexFunc(share.AccessRules, func(rule domain.AccessRule) bool {
		return rule.Type == accessType && rule.To == accessTo
	})
}

func clone(share domain.Share) domain.Share {
	if share.ExportLocation != nil {
		location := *share.ExportLocation
		share.ExportLocation = &location
	}
	share.AccessRules = slices.Clone(share.AccessRules)
	return share
}
