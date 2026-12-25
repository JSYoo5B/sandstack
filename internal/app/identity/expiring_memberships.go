package identity

import (
	"math/big"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	defaultAuthorizationTTLMinutes = 0
	maxPythonYear                  = 9999
)

type activeMembership struct {
	groupID   string
	expiresAt time.Time
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py#L467-L493
func (s *Service) activeMemberships(userID string) ([]activeMembership, error) {
	var active []activeMembership
	now := s.now()
	for _, record := range s.resources.ListExpiringMemberships(userID) {
		ttl := big.NewInt(defaultAuthorizationTTLMinutes)
		provider, found := s.resources.GetIdentityProvider(record.IdentityProviderID)
		if found && provider.AuthorizationTTL != nil && provider.AuthorizationTTL.Sign() != 0 {
			ttl = provider.AuthorizationTTL
		}
		seconds := new(big.Int).Mul(ttl, big.NewInt(int64(time.Minute/time.Second)))
		seconds.Add(seconds, big.NewInt(record.LastVerified.Unix()))
		if !seconds.IsInt64() {
			return nil, ErrUnexpected
		}
		expiresAt := time.Unix(seconds.Int64(), int64(record.LastVerified.Nanosecond())).UTC()
		if expiresAt.Year() < 1 || expiresAt.Year() > maxPythonYear {
			return nil, ErrUnexpected
		}
		if expiresAt.After(now) {
			active = append(active, activeMembership{groupID: record.GroupID, expiresAt: expiresAt})
		}
	}
	return active, nil
}

func (s *Service) userAssignmentGraph(userID, targetID string) domain.AssignmentGraph {
	graph := s.resources.UserAssignmentGraph(userID, targetID)
	active, err := s.activeMemberships(userID)
	if err != nil {
		return graph
	}
	for _, membership := range active {
		graph.ExpiringMemberships = append(graph.ExpiringMemberships,
			domain.Membership{GroupID: membership.groupID, UserID: userID})
	}
	return graph
}

func (s *Service) assignmentGraph() domain.AssignmentGraph {
	graph := s.resources.AssignmentGraph()
	for _, userID := range s.resources.ListExpiringMembershipUserIDs() {
		active, err := s.activeMemberships(userID)
		if err != nil {
			continue
		}
		for _, membership := range active {
			graph.ExpiringMemberships = append(graph.ExpiringMemberships,
				domain.Membership{GroupID: membership.groupID, UserID: userID})
		}
	}
	return graph
}
