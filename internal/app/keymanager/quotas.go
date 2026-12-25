package keymanager

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// ProjectQuotas lists the configured quotas in creation order.
func (s *Service) ProjectQuotas() []domain.ProjectQuotas {
	s.mu.Lock()
	defer s.mu.Unlock()

	return cloneAll(s.quotas)
}

func (s *Service) ProjectQuota(projectID string) (domain.ProjectQuotas, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	quotas := s.findQuotas(projectID)
	if quotas == nil {
		return domain.ProjectQuotas{}, ErrProjectQuotasNotFound
	}
	return quotas.Clone(), nil
}

func (s *Service) findQuotas(projectID string) *domain.ProjectQuotas {
	for _, quotas := range s.quotas {
		if quotas.ProjectID == projectID {
			return quotas
		}
	}
	return nil
}

// SetProjectQuotas configures the given limits and keeps the project's others.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/model/repositories.py#L2289-L2311
func (s *Service) SetProjectQuotas(projectID string, limits map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	quotas := s.findQuotas(projectID)
	if quotas == nil {
		quotas = &domain.ProjectQuotas{ProjectID: projectID, Limits: map[string]int64{}}
		s.quotas = append(s.quotas, quotas)
	}
	maps.Copy(quotas.Limits, limits)
}

func (s *Service) DeleteProjectQuotas(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	quotas := s.findQuotas(projectID)
	if quotas == nil {
		return ErrProjectQuotasNotFound
	}
	s.quotas = slices.DeleteFunc(s.quotas, func(other *domain.ProjectQuotas) bool { return other == quotas })
	return nil
}

// EffectiveQuotas gives the limit of every resource, configured or default.
func (s *Service) EffectiveQuotas(projectID string) map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	limits := map[string]int64{}
	for _, resource := range domain.QuotaResources {
		limits[resource] = s.limit(projectID, resource)
	}
	return limits
}

func (s *Service) limit(projectID, resource string) int64 {
	if quotas := s.findQuotas(projectID); quotas != nil {
		if limit, configured := quotas.Limits[resource]; configured {
			return limit
		}
	}
	return domain.UnlimitedQuota
}

// CheckQuota fails when the project may not create another resource. As in
// Barbican it is a step before the creation, so concurrent requests can pass it
// together.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/quota.py#L178-L205
func (s *Service) CheckQuota(projectID, resource string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit := s.limit(projectID, resource)
	if limit >= 0 && s.used(projectID, resource) >= limit {
		return ErrQuotaReached
	}
	return nil
}

func (s *Service) used(projectID, resource string) int64 {
	var count int64
	countIf := func(owned bool) {
		if owned {
			count++
		}
	}
	switch resource {
	case domain.QuotaSecrets:
		now := s.now()
		for _, secret := range s.secrets {
			countIf(secret.ProjectID == projectID && !secret.Expired(now))
		}
	case domain.QuotaOrders:
		for _, order := range s.orders {
			countIf(order.ProjectID == projectID)
		}
	case domain.QuotaContainers:
		for _, container := range s.containers {
			countIf(container.ProjectID == projectID)
		}
	}
	return count
}

// leftoverConsumers counts, for each project, the consumers that outlive their
// secret or container. Barbican removes one default page of them with it. The
// others stay in its database, where they count toward the quota but no request
// reaches them.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L258-L290
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/containers.py#L81-L103
type leftoverConsumers struct {
	ofSecrets, ofContainers map[string]int64
}

const defaultPage = 10

func leaveConsumers[T any](counts map[string]int64, consumers []T, projectOf func(T) string) map[string]int64 {
	if len(consumers) <= defaultPage {
		return counts
	}
	if counts == nil {
		counts = make(map[string]int64)
	}
	for _, consumer := range consumers[defaultPage:] {
		counts[projectOf(consumer)]++
	}
	return counts
}

// CheckSecretConsumerQuota counts the consumers of secrets that the project
// registered, in any project's secrets.
func (s *Service) CheckSecretConsumerQuota(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	used := s.leftovers.ofSecrets[projectID]
	for _, secret := range s.secrets {
		for _, consumer := range secret.Consumers {
			if consumer.ProjectID == projectID {
				used++
			}
		}
	}
	return s.checkConsumers(projectID, used)
}

// CheckContainerConsumerQuota counts the consumers of containers separately
// from those of secrets, against the same limit.
func (s *Service) CheckContainerConsumerQuota(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	used := s.leftovers.ofContainers[projectID]
	for _, container := range s.containers {
		for _, consumer := range container.Consumers {
			if consumer.ProjectID == projectID {
				used++
			}
		}
	}
	return s.checkConsumers(projectID, used)
}

func (s *Service) checkConsumers(projectID string, used int64) error {
	if limit := s.limit(projectID, domain.QuotaConsumers); limit >= 0 && used >= limit {
		return ErrQuotaReached
	}
	return nil
}
