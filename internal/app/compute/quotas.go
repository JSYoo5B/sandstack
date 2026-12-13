package compute

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	QuotaCores                    = "cores"
	QuotaFixedIPs                 = "fixed_ips"
	QuotaFloatingIPs              = "floating_ips"
	QuotaInjectedFileContentBytes = "injected_file_content_bytes"
	QuotaInjectedFilePathBytes    = "injected_file_path_bytes"
	QuotaInjectedFiles            = "injected_files"
	QuotaInstances                = "instances"
	QuotaKeyPairs                 = "key_pairs"
	QuotaMetadataItems            = "metadata_items"
	QuotaRAM                      = "ram"
	QuotaSecurityGroupRules       = "security_group_rules"
	QuotaSecurityGroups           = "security_groups"
	QuotaServerGroupMembers       = "server_group_members"
	QuotaServerGroups             = "server_groups"

	DefaultQuotaClass = "default"
	unlimited         = -1
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/quota.py#L57-L183
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L1417-L1447
var quotaDefaults = map[string]int{
	QuotaCores:                    20,
	QuotaFixedIPs:                 unlimited,
	QuotaFloatingIPs:              unlimited,
	QuotaInjectedFileContentBytes: 10 * 1024,
	QuotaInjectedFilePathBytes:    255,
	QuotaInjectedFiles:            5,
	QuotaInstances:                10,
	QuotaKeyPairs:                 100,
	QuotaMetadataItems:            128,
	QuotaRAM:                      50 * 1024,
	QuotaSecurityGroupRules:       unlimited,
	QuotaSecurityGroups:           unlimited,
	QuotaServerGroupMembers:       10,
	QuotaServerGroups:             10,
}

// QuotaResources lists Nova's quota resources in the order of its engine.
var QuotaResources = slices.Sorted(maps.Keys(quotaDefaults))

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L152
var perProjectQuotas = []string{QuotaFixedIPs, QuotaFloatingIPs}

var ErrInvalidQuotaLimit = errors.New("the quota limit is invalid")

// QuotaLimitError carries Nova's message for a rejected quota limit.
type QuotaLimitError struct {
	Message string
}

func (e *QuotaLimitError) Error() string { return e.Message }

func (e *QuotaLimitError) Unwrap() error { return ErrInvalidQuotaLimit }

// QuotaValue is one requested limit, in request order.
type QuotaValue struct {
	Resource string
	Limit    int
}

// QuotaUsage is a limit with the usage Nova reports beside it.
type QuotaUsage struct {
	Limit int
	InUse int
}

type quotaStore struct {
	classes  map[string]map[string]int
	projects map[string]map[string]int
	users    map[string]map[string]map[string]int
}

func newQuotaStore() quotaStore {
	return quotaStore{
		classes:  map[string]map[string]int{},
		projects: map[string]map[string]int{},
		users:    map[string]map[string]map[string]int{},
	}
}

func (q quotaStore) classLimit(class, resource string) int {
	if limit, ok := q.classes[class][resource]; ok {
		return limit
	}
	return quotaDefaults[resource]
}

func (q quotaStore) projectLimit(projectID, resource string) int {
	if limit, ok := q.projects[projectID][resource]; ok {
		return limit
	}
	return q.classLimit(DefaultQuotaClass, resource)
}

func (q quotaStore) userLimit(projectID, userID, resource string) int {
	if limit, ok := q.users[projectID][userID][resource]; ok {
		return limit
	}
	return q.projectLimit(projectID, resource)
}

func (q quotaStore) limits(projectID, userID string) map[string]int {
	limits := make(map[string]int, len(QuotaResources))
	for _, resource := range QuotaResources {
		if userID == "" {
			limits[resource] = q.projectLimit(projectID, resource)
		} else {
			limits[resource] = q.userLimit(projectID, userID, resource)
		}
	}
	return limits
}

func (q quotaStore) userQuotaSet(projectID, userID string, resources ...string) bool {
	for _, resource := range resources {
		if _, ok := q.users[projectID][userID][resource]; ok {
			return true
		}
	}
	return false
}

func quotaUnlimited(value int) bool {
	return value <= unlimited
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L300-L349
func (s *Service) settableQuota(projectID, userID, resource string) (minimum, maximum int) {
	limit := s.quotas.projectLimit(projectID, resource)
	remains := limit
	for _, user := range s.quotas.users[projectID] {
		if value, ok := user[resource]; ok {
			remains -= value
		}
	}
	if userID != "" {
		maximum = unlimited
		set := s.quotas.users[projectID][userID][resource]
		if !quotaUnlimited(remains) && !quotaUnlimited(set) {
			maximum = remains + set
		}
		return s.quotaUsage(projectID, userID)[resource], maximum
	}
	used := unlimited
	if !quotaUnlimited(limit) && !quotaUnlimited(remains) {
		used = limit - remains
	}
	return max(used, s.quotaUsage(projectID, "")[resource]), unlimited
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L146-L205
func (s *Service) quotaUsage(projectID, userID string) map[string]int {
	usage := map[string]int{}
	for _, record := range s.servers {
		server := record.server
		if server.ProjectID != projectID || (userID != "" && server.UserID != userID) {
			continue
		}
		usage[QuotaInstances]++
		if flavor, err := s.GetFlavor(server.FlavorID); err == nil {
			usage[QuotaCores] += flavor.VCPUs
			usage[QuotaRAM] += flavor.RAMMiB
		}
	}
	for _, group := range s.groups {
		if group.ProjectID == projectID && (userID == "" || group.UserID == userID) {
			usage[QuotaServerGroups]++
		}
	}
	return usage
}

// QuotaSet returns the limits of the project, or of the user in the project
// when userID is set.
func (s *Service) QuotaSet(projectID, userID string) map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.quotas.limits(projectID, userID)
}

// QuotaDetail returns the limits with the usage counted for the project or
// the user in the project.
func (s *Service) QuotaDetail(projectID, userID string) map[string]QuotaUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	usage := s.quotaUsage(projectID, userID)
	detail := make(map[string]QuotaUsage, len(QuotaResources))
	for resource, limit := range s.quotas.limits(projectID, userID) {
		detail[resource] = QuotaUsage{Limit: limit, InUse: usage[resource]}
	}
	return detail
}

// QuotaDefaults returns the default quota class with Nova's configured
// defaults for the resources it does not set.
func (s *Service) QuotaDefaults() map[string]int {
	return s.QuotaClass(DefaultQuotaClass)
}

// UpdateQuotaSet validates every value before it stores any, unless force
// skips the range checks, and returns the resulting limits.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L163-L218
func (s *Service) UpdateQuotaSet(
	projectID, userID string, values []QuotaValue, force bool,
) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !force {
		for _, value := range values {
			minimum, maximum := s.settableQuota(projectID, userID, value.Resource)
			if err := validateQuotaLimit(value, minimum, maximum); err != nil {
				return nil, err
			}
		}
	}
	for _, value := range values {
		if userID == "" || slices.Contains(perProjectQuotas, value.Resource) {
			setQuota(s.quotas.projects, projectID, value.Resource, value.Limit)
			continue
		}
		if s.quotas.users[projectID] == nil {
			s.quotas.users[projectID] = map[string]map[string]int{}
		}
		setQuota(s.quotas.users[projectID], userID, value.Resource, value.Limit)
	}
	return s.quotas.limits(projectID, userID), nil
}

func setQuota(limits map[string]map[string]int, owner, resource string, limit int) {
	if limits[owner] == nil {
		limits[owner] = map[string]int{}
	}
	limits[owner][resource] = limit
}

func validateQuotaLimit(value QuotaValue, minimum, maximum int) error {
	infinite := func(limit int) float64 {
		if limit == unlimited {
			return float64(1 << 62)
		}
		return float64(limit)
	}
	if infinite(value.Limit) < infinite(minimum) {
		return &QuotaLimitError{Message: fmt.Sprintf(
			"Quota limit %d for %s must be greater than or equal to already used and reserved %d.",
			value.Limit, value.Resource, minimum)}
	}
	if infinite(value.Limit) > infinite(maximum) {
		return &QuotaLimitError{Message: fmt.Sprintf(
			"Quota limit %d for %s must be less than or equal to %d.", value.Limit, value.Resource, maximum)}
	}
	return nil
}

// DeleteQuotaSet removes the user's stored limits, or the project's and
// every user's in it when userID is empty.
func (s *Service) DeleteQuotaSet(projectID, userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if userID != "" {
		delete(s.quotas.users[projectID], userID)
		return
	}
	delete(s.quotas.projects, projectID)
	delete(s.quotas.users, projectID)
}

// QuotaClass returns the class limits with Nova's configured defaults for
// the resources the class does not set.
func (s *Service) QuotaClass(class string) map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	limits := make(map[string]int, len(QuotaResources))
	for _, resource := range QuotaResources {
		limits[resource] = s.quotas.classLimit(class, resource)
	}
	return limits
}

// UpdateQuotaClass stores the class limits and returns the class.
func (s *Service) UpdateQuotaClass(class string, values []QuotaValue) map[string]int {
	s.mu.Lock()
	for _, value := range values {
		setQuota(s.quotas.classes, class, value.Resource, value.Limit)
	}
	s.mu.Unlock()
	return s.QuotaClass(class)
}
