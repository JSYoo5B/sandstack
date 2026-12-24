package compute

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrQuotaExceeded       = errors.New("quota exceeded")
	errQuotaRequestUnknown = errors.New("quota exceeded for a resource the request does not change")
)

// QuotaExceededError carries Nova's message for an action refused by quota.
type QuotaExceededError struct {
	Message string
}

func (e *QuotaExceededError) Error() string { return e.Message }

func (e *QuotaExceededError) Unwrap() error { return ErrQuotaExceeded }

type RevertQuotaError struct {
	Class string
}

func (e *RevertQuotaError) Error() string { return "reverting the resize exceeds quota" }

var instanceQuotaResources = []string{QuotaInstances, QuotaCores, QuotaRAM}

type quotaOver struct {
	resources []string
	quotas    map[string]int
	userScope bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L467-L617
func (q quotaStore) checkProjectAndUser(
	projectID, userID string, resources []string, projectValues, userValues map[string]int,
) quotaOver {
	quotas := map[string]int{}
	userQuotas := map[string]int{}
	for _, resource := range resources {
		quotas[resource] = q.projectLimit(projectID, resource)
		userQuotas[resource] = q.userLimit(projectID, userID, resource)
	}
	if projectValues == nil || userValues == nil {
		values := projectValues
		if values == nil {
			values = userValues
		}
		merged := map[string]int{}
		var overs []string
		for _, resource := range resources {
			merged[resource] = min(quotas[resource], userQuotas[resource])
			if merged[resource] >= 0 && merged[resource] < values[resource] {
				overs = append(overs, resource)
			}
		}
		slices.Sort(overs)
		return quotaOver{resources: overs, quotas: merged}
	}
	over := quotaOver{quotas: quotas}
	for _, resource := range resources {
		switch {
		case quotas[resource] >= 0 && quotas[resource] < projectValues[resource]:
			over.resources = append(over.resources, resource)
		case userQuotas[resource] >= 0 && userQuotas[resource] < userValues[resource]:
			over.resources = append(over.resources, resource)
			over.userScope = true
		}
	}
	if over.userScope {
		over.quotas = userQuotas
	}
	slices.Sort(over.resources)
	return over
}

func addDeltas(usage map[string]int, deltas map[string]int, resources []string) map[string]int {
	values := map[string]int{}
	for _, resource := range resources {
		values[resource] = usage[resource] + deltas[resource]
	}
	return values
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1233-L1243
func tooManyInstances(over quotaOver, usages map[string]int, requested map[string]string) error {
	var reqs, useds, alloweds []string
	for _, resource := range over.resources {
		value, ok := requested[resource]
		if !ok {
			return errQuotaRequestUnknown
		}
		reqs = append(reqs, value)
		useds = append(useds, strconv.Itoa(usages[resource]))
		alloweds = append(alloweds, strconv.Itoa(over.quotas[resource]))
	}
	overs := strings.Join(over.resources, ", ")
	return &QuotaExceededError{Message: fmt.Sprintf(
		"Quota exceeded for %s: Requested %s, but already used %s of %s %s",
		overs, strings.Join(reqs, ", "), strings.Join(useds, ", "), strings.Join(alloweds, ", "), overs)}
}

// checkInstanceQuota returns how many servers of the flavor, between
// minCount and maxCount, the project and user may create.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1134-L1230
func (s *Service) checkInstanceQuota(
	projectID, userID string, flavor domain.Flavor, minCount, maxCount int,
) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.instanceQuota(projectID, userID, flavor, minCount, maxCount)
}

func (s *Service) instanceQuota(
	projectID, userID string, flavor domain.Flavor, minCount, maxCount int,
) (int, error) {
	projectUsages := s.quotaUsage(projectID, "")
	var userUsages map[string]int
	if s.quotas.userQuotaSet(projectID, userID, instanceQuotaResources...) {
		userUsages = s.quotaUsage(projectID, userID)
	}
	for {
		deltas := map[string]int{
			QuotaInstances: maxCount, QuotaCores: maxCount * flavor.VCPUs, QuotaRAM: maxCount * flavor.RAMMiB,
		}
		var userValues map[string]int
		if userUsages != nil {
			userValues = addDeltas(userUsages, deltas, instanceQuotaResources)
		}
		over := s.quotas.checkProjectAndUser(projectID, userID, instanceQuotaResources,
			addDeltas(projectUsages, deltas, instanceQuotaResources), userValues)
		if len(over.resources) == 0 {
			return maxCount, nil
		}
		usages := projectUsages
		if over.userScope {
			usages = userUsages
		}
		allowed := instanceHeadroom(over.quotas, usages, flavor)
		if allowed >= minCount && allowed < maxCount {
			maxCount = allowed
			continue
		}
		instances := strconv.Itoa(minCount)
		if minCount != maxCount {
			instances += "-" + strconv.Itoa(maxCount)
		}
		return 0, tooManyInstances(over, usages, map[string]string{
			QuotaInstances: instances,
			QuotaCores:     strconv.Itoa(deltas[QuotaCores]),
			QuotaRAM:       strconv.Itoa(deltas[QuotaRAM]),
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1110-L1131
func instanceHeadroom(quotas, usages map[string]int, flavor domain.Flavor) int {
	instances := quotas[QuotaInstances] - usages[QuotaInstances]
	allowed := instances
	for resource, size := range map[string]int{QuotaCores: flavor.VCPUs, QuotaRAM: flavor.RAMMiB} {
		if size > 0 && quotas[resource] >= 0 {
			allowed = min(allowed, max(quotas[resource]-usages[resource], 0)/size)
		}
	}
	return allowed
}

// checkRevertQuota checks the cores and RAM that reverting a downsize takes
// back, with the compute lock held.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4143-L4158
func (s *Service) checkRevertQuota(projectID string, server domain.Server) error {
	err := s.checkUpsizeQuota(projectID, server, server.Flavor.Flavor, server.Resize.Flavor.Flavor)
	switch {
	case errors.Is(err, errQuotaRequestUnknown):
		return &RevertQuotaError{Class: "KeyError"}
	case err != nil:
		return &RevertQuotaError{Class: "nova.exception.TooManyInstances"}
	}
	return nil
}

// checkUpsizeQuota checks the added cores and RAM of a resize with the
// compute lock held.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4093-L4140
func (s *Service) checkUpsizeQuota(projectID string, server domain.Server, current, target domain.Flavor) error {
	requested := map[string]string{}
	deltas := map[string]int{}
	if delta := target.VCPUs - current.VCPUs; delta > 0 {
		deltas[QuotaCores] = delta
		requested[QuotaCores] = strconv.Itoa(delta)
	}
	if delta := target.RAMMiB - current.RAMMiB; delta > 0 {
		deltas[QuotaRAM] = delta
		requested[QuotaRAM] = strconv.Itoa(delta)
	}
	if len(deltas) == 0 {
		return nil
	}
	resources := []string{QuotaCores, QuotaRAM}
	projectUsages := s.quotaUsage(projectID, "")
	userUsages := s.quotaUsage(projectID, server.UserID)
	over := s.quotas.checkProjectAndUser(projectID, server.UserID, resources,
		addDeltas(projectUsages, deltas, resources), addDeltas(userUsages, deltas, resources))
	if len(over.resources) == 0 {
		return nil
	}
	usages := projectUsages
	if over.userScope {
		usages = userUsages
	}
	return tooManyInstances(over, usages, requested)
}

// KeyPairQuota returns the key pair limit that applies to the user of the
// project.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L7203-L7211
func (s *Service) KeyPairQuota(projectID, userID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return min(s.quotas.projectLimit(projectID, QuotaKeyPairs), s.quotas.userLimit(projectID, userID, QuotaKeyPairs))
}

func quotaAllows(limit, value int) bool {
	return limit < 0 || value <= limit
}

// metadataQuota returns the project limit and whether the item count is
// within the project and user limits, with the compute lock held.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L530-L548
func (s *Service) metadataQuota(projectID, userID string, items int) (int, bool) {
	limit := s.quotas.projectLimit(projectID, QuotaMetadataItems)
	return limit, quotaAllows(limit, items) &&
		quotaAllows(s.quotas.userLimit(projectID, userID, QuotaMetadataItems), items)
}

func (s *Service) metadataQuotaUnlocked(projectID, userID string, items int) (int, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.metadataQuota(projectID, userID, items)
}
