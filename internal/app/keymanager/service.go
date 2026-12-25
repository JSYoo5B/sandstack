// Package keymanager keeps Key Manager secrets, containers and orders in memory.
//
// It is a test double: payloads are neither encrypted nor protected.
package keymanager

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

var (
	ErrSecretNotFound            = errors.New("secret not found")
	ErrSecretHasPayload          = errors.New("secret already has a payload")
	ErrSecretHasConsumers        = errors.New("secret has consumers")
	ErrMetadatumExists           = errors.New("secret metadata key already exists")
	ErrMetadatumNotFound         = errors.New("secret metadata key not found")
	ErrContainerNotFound         = errors.New("container not found")
	ErrContainerSecretExists     = errors.New("container already holds the secret under that name")
	ErrContainerSecretNotFound   = errors.New("container does not hold the secret under that name")
	ErrConsumerNotFound          = errors.New("consumer not found")
	ErrConsumerOwnershipMismatch = errors.New("consumer belongs to another project")
	ErrOrderNotFound             = errors.New("order not found")
	ErrOrderNotPending           = errors.New("order is not pending")
	ErrProjectQuotasNotFound     = errors.New("project quotas not found")
	ErrQuotaReached              = errors.New("quota reached")
	ErrTransportKeyNotFound      = errors.New("transport key not found")
	ErrStorePluginNotFound       = errors.New("no secret store for the transport key")
)

// ReferencedSecretError names the container reference whose secret the caller's
// project does not hold.
type ReferencedSecretError struct{ Name *string }

func (*ReferencedSecretError) Error() string { return "referenced secret not found" }

func (*ReferencedSecretError) Is(target error) bool { return target == ErrSecretNotFound }

type Service struct {
	mu         sync.Mutex
	now        func() time.Time
	newID      func() string
	random     io.Reader
	secrets    []*domain.Secret
	containers []*domain.Container
	orders     []*domain.Order
	quotas     []*domain.ProjectQuotas
	leftovers  leftoverConsumers
	holdOrders bool

	// transportKeys belong to no project.
	transportKeys []*domain.TransportKey

	// generations cancels the background generation of an order's keys.
	generations map[string]context.CancelFunc
	// generationSlots holds one slot for each lane that has been used.
	generationSlots map[generationLane]chan struct{}
}

// New creates an empty service. Generated keys take their randomness from
// random, which concurrent orders read at the same time.
func New(now func() time.Time, newID func() string, random io.Reader) *Service {
	return &Service{
		now: now, newID: newID, random: random,
		generations: map[string]context.CancelFunc{}, generationSlots: map[generationLane]chan struct{}{},
	}
}

// Reset drops every secret, container, order, quota and transport key, stops
// holding orders and cancels the generation of keys.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id := range s.generations {
		s.cancelGeneration(id)
	}
	s.secrets, s.containers, s.orders, s.quotas, s.holdOrders = nil, nil, nil, nil, false
	s.transportKeys, s.leftovers = nil, leftoverConsumers{}
	// What still runs keeps its old slot until it notices the cancellation.
	s.generationSlots = map[generationLane]chan struct{}{}
}

// Database timestamps keep microseconds.
func (s *Service) timestamp() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func applyACL(current *domain.ACL, change domain.ACLChange, replace bool, now time.Time) *domain.ACL {
	acl := current.Clone()
	if acl == nil {
		acl = &domain.ACL{ProjectAccess: true, CreatedAt: now}
	}
	if replace {
		acl.ProjectAccess, acl.Users = true, nil
	}
	if change.ProjectAccess != nil {
		acl.ProjectAccess = *change.ProjectAccess
	}
	if change.Users != nil {
		acl.Users = nil
		for _, user := range *change.Users {
			if !slices.Contains(acl.Users, user) {
				acl.Users = append(acl.Users, user)
			}
		}
	}
	acl.UpdatedAt = now
	return acl
}

func cloneAll[T interface{ Clone() T }](records []*T) []T {
	cloned := make([]T, len(records))
	for i, record := range records {
		cloned[i] = (*record).Clone()
	}
	return cloned
}
