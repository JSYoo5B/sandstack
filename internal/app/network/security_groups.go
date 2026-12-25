package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	defaultSecurityGroupName = "default"
	defaultSecurityGroupID   = "9e19d5b5-73f3-41c2-bcd5-d7e6c83d6d2d"
	defaultIPv4EgressID      = "2af0ffd1-75e3-4b76-9c3c-49d7ed7dc6a3"
	defaultIPv6EgressID      = "4c1e96fb-837f-4494-a3be-96ac09b9291e"
	defaultIPv4IngressID     = "33aa02ab-8045-4e87-a724-491be582c6fe"
	defaultIPv6IngressID     = "4025f933-de76-4940-aeaf-70248b39f59c"
)

var (
	ErrSecurityGroupNotFound      = errors.New("security group not found")
	ErrSecurityGroupInUse         = errors.New("security group is bound to a port")
	ErrSecurityGroupConflict      = domain.ErrSecurityGroupConflict
	ErrSecurityGroupDefaultName   = errors.New("the default security group name is reserved")
	ErrSecurityGroupDefaultDelete = errors.New("the default security group cannot be deleted")
)

type SecurityGroupNotFoundError struct{ ID string }

func (e *SecurityGroupNotFoundError) Error() string {
	return ErrSecurityGroupNotFound.Error() + ": " + e.ID
}

func (e *SecurityGroupNotFoundError) Unwrap() error { return ErrSecurityGroupNotFound }

// portSecurityGroups resolves a port's visible groups while the write lock is held.
func (s *Service) portSecurityGroups(projectID string, requested *[]string, anyProject bool) ([]string, error) {
	defaultID, err := s.ensureDefaultSecurityGroup(projectID)
	if err != nil {
		return nil, err
	}
	if requested == nil {
		return []string{defaultID}, nil
	}
	var hasStateful, hasStateless bool
	var missing []string
	for _, id := range *requested {
		group, found := s.securityGroups[id]
		if !found || !anyProject && !s.visibleSecurityGroup(group, projectID) {
			missing = append(missing, id)
			continue
		}
		hasStateful = hasStateful || group.Stateful
		hasStateless = hasStateless || !group.Stateful
	}
	if len(missing) > 0 {
		return nil, &SecurityGroupNotFoundError{ID: strings.Join(missing, ", ")}
	}
	if hasStateful && hasStateless {
		return nil, ErrSecurityGroupConflict
	}
	return slices.Clone(*requested), nil
}

type SecurityGroupFilter struct {
	IDs            []string
	Names          []string
	Descriptions   []string
	Revisions      RevisionFilter
	StatefulStates []bool
	SharedStates   []bool
	ProjectIDs     []string
	TenantIDs      []string
	Tags           TagFilter
	AllProjects    bool
}

func (f SecurityGroupFilter) matches(group domain.SecurityGroup) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, group.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, group.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, group.Description)) &&
		f.Revisions.matches(group.StandardAttributes) &&
		(len(f.StatefulStates) == 0 || slices.Contains(f.StatefulStates, group.Stateful)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, group.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, group.ProjectID)) &&
		f.Tags.matches(group.Tags)
}

func (s *Service) ListSecurityGroups(projectID string, filter SecurityGroupFilter) ([]domain.SecurityGroup, error) {
	page, err := s.ListSecurityGroupsPage(projectID, filter, SecurityGroupPageOptions{})
	return page.Items, err
}

func (s *Service) ListSecurityGroupsPage(
	projectID string, filter SecurityGroupFilter, options SecurityGroupPageOptions,
) (Page[domain.SecurityGroup], error) {
	groups := []domain.SecurityGroup{}
	var marker *domain.SecurityGroup
	s.mu.Lock()
	if err := s.ensureListedDefaultGroup(projectID, filter.AllProjects, filter.ProjectIDs, filter.TenantIDs); err != nil {
		s.mu.Unlock()
		return Page[domain.SecurityGroup]{}, err
	}
	if options.Limit > 0 && options.Marker != "" {
		if group, exists := s.securityGroups[options.Marker]; exists &&
			(filter.AllProjects || s.visibleSecurityGroup(group, projectID)) {
			marker = &group
		}
	}
	for _, group := range s.securityGroups {
		if (filter.AllProjects || s.visibleSecurityGroup(group, projectID)) && filter.matches(group) &&
			(len(filter.SharedStates) == 0 || filter.SharedStates[0] == s.securityGroupSharedWith(group.ID, projectID)) {
			groups = append(groups, cloneSecurityGroup(group))
		}
	}
	s.mu.Unlock()
	return paginate(groups, options.PageOptions, marker, securityGroupSortFields,
		func(group domain.SecurityGroup) string { return group.ID },
	), nil
}

func (s *Service) GetSecurityGroup(projectID, id string) (domain.SecurityGroup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	group, found := s.securityGroups[id]
	if !found || !s.visibleSecurityGroup(group, projectID) {
		return domain.SecurityGroup{}, ErrSecurityGroupNotFound
	}
	return cloneSecurityGroup(group), nil
}

func (s *Service) CreateSecurityGroup(projectID, name, description string, stateful bool) (domain.SecurityGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createSecurityGroupLocked(projectID, name, description, stateful)
}

func (s *Service) createSecurityGroupLocked(projectID, name, description string, stateful bool) (domain.SecurityGroup, error) {
	if strings.EqualFold(name, defaultSecurityGroupName) {
		return domain.SecurityGroup{}, ErrSecurityGroupDefaultName
	}
	if err := s.checkSecurityGroupQuotaLocked(projectID); err != nil {
		return domain.SecurityGroup{}, err
	}
	if _, err := s.ensureDefaultSecurityGroup(projectID); err != nil {
		return domain.SecurityGroup{}, err
	}

	templates := s.templateRules(false)
	if err := s.checkSecurityGroupRuleQuotaLocked(projectID, len(templates)); err != nil {
		return domain.SecurityGroup{}, err
	}

	// Reserve the group ID and every rule ID before publishing any resource.
	ids, err := s.allocateGroupIDs(len(templates) + 1)
	if err != nil {
		return domain.SecurityGroup{}, err
	}
	rules, err := s.rulesFromTemplates(templates, ids)
	if err != nil {
		return domain.SecurityGroup{}, err
	}
	group := domain.SecurityGroup{
		ID:          ids[0],
		Name:        name,
		Description: description,
		ProjectID:   projectID,
		Stateful:    stateful,
		Rules:       rules,
	}
	s.stampSecurityGroup(&group)
	s.securityGroups[group.ID] = group
	for _, rule := range group.Rules {
		s.securityGroupRuleGroups[rule.ID] = group.ID
	}
	return cloneSecurityGroup(group), nil
}

func (s *Service) DeleteSecurityGroup(projectID, groupID string, ifMatch ...*RevisionMatch) error {
	return s.DeleteSecurityGroupAs(projectID, groupID, false, ifMatch...)
}

// DeleteSecurityGroupAs lets an administrator delete an unused default group,
// which is created again when the project next needs it.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L266-L305
func (s *Service) DeleteSecurityGroupAs(
	projectID, groupID string, admin bool, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, found := s.securityGroups[groupID]
	if !found || !s.visibleSecurityGroup(group, projectID) {
		return ErrSecurityGroupNotFound
	}
	if group.ProjectID != projectID {
		return ErrSecurityGroupForbidden
	}
	for _, port := range s.ports {
		if slices.Contains(port.SecurityGroups, groupID) {
			return ErrSecurityGroupInUse
		}
	}
	isDefault := s.defaultSecurityGroups[projectID] == groupID
	if isDefault && !admin {
		return ErrSecurityGroupDefaultDelete
	}
	if err := checkRevision(ifMatch, group.StandardAttributes); err != nil {
		return err
	}
	delete(s.securityGroups, groupID)
	if isDefault {
		delete(s.defaultSecurityGroups, projectID)
	}
	s.deleteRBACPoliciesForObject(domain.RBACObjectSecurityGroup, groupID)
	for _, rule := range group.Rules {
		delete(s.securityGroupRuleGroups, rule.ID)
	}
	for id, other := range s.securityGroups {
		other.Rules = slices.DeleteFunc(other.Rules, func(rule domain.SecurityGroupRule) bool {
			if rule.RemoteGroupID != groupID {
				return false
			}
			delete(s.securityGroupRuleGroups, rule.ID)
			return true
		})
		s.securityGroups[id] = other
	}
	return nil
}

func (s *Service) resetSecurityGroups() {
	s.securityGroups = make(map[string]domain.SecurityGroup)
	s.securityGroupRuleGroups = make(map[string]string)
	s.defaultSecurityGroups = make(map[string]string)
	s.defaultRules = seededDefaultRules()
	ids := []string{
		defaultSecurityGroupID, defaultIPv4EgressID, defaultIPv6EgressID, defaultIPv4IngressID, defaultIPv6IngressID,
	}
	rules, _ := s.rulesFromTemplates(s.templateRules(true), ids)
	s.publishDefaultSecurityGroup(defaultSecurityGroup(s.seed.ProjectID, ids[0], rules))
}

// ensureListedDefaultGroup creates the default group of the project that a list
// filter names first. Only an administrator may create one for another project.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L166-L189
func (s *Service) ensureListedDefaultGroup(callerID string, admin bool, projectIDs, tenantIDs []string) error {
	if callerID == NoProject {
		return nil
	}
	projectID := callerID
	if len(projectIDs) > 0 {
		projectID = projectIDs[0]
	} else if len(tenantIDs) > 0 {
		projectID = tenantIDs[0]
	}
	if projectID == "" {
		projectID = callerID
	}
	if projectID != callerID && !admin {
		return nil
	}
	_, err := s.ensureDefaultSecurityGroup(projectID)
	return err
}

func (s *Service) ensureDefaultSecurityGroup(projectID string) (string, error) {
	if id, found := s.defaultSecurityGroups[projectID]; found {
		return id, nil
	}
	templates := s.templateRules(true)
	if err := s.checkSecurityGroupRuleQuotaLocked(projectID, len(templates)); err != nil {
		return "", err
	}
	ids, err := s.allocateGroupIDs(len(templates) + 1)
	if err != nil {
		return "", err
	}
	rules, err := s.rulesFromTemplates(templates, ids)
	if err != nil {
		return "", err
	}
	s.publishDefaultSecurityGroup(defaultSecurityGroup(projectID, ids[0], rules))
	return ids[0], nil
}

func (s *Service) publishDefaultSecurityGroup(group domain.SecurityGroup) {
	s.stampSecurityGroup(&group)
	s.securityGroups[group.ID] = group
	s.defaultSecurityGroups[group.ProjectID] = group.ID
	for _, rule := range group.Rules {
		s.securityGroupRuleGroups[rule.ID] = group.ID
	}
}

func defaultSecurityGroup(projectID, id string, rules []domain.SecurityGroupRule) domain.SecurityGroup {
	return domain.SecurityGroup{
		ID:          id,
		Name:        defaultSecurityGroupName,
		Description: "Default security group",
		ProjectID:   projectID,
		Stateful:    true,
		Rules:       rules,
	}
}

func (s *Service) stampSecurityGroup(group *domain.SecurityGroup) {
	group.StandardAttributes = s.newStandardAttributes(1)
	for i := range group.Rules {
		group.Rules[i].StandardAttributes = s.newStandardAttributes(0)
	}
}

func cloneSecurityGroup(group domain.SecurityGroup) domain.SecurityGroup {
	group.Rules = slices.Clone(group.Rules)
	for i := range group.Rules {
		group.Rules[i] = cloneSecurityGroupRule(group.Rules[i])
	}
	group.Tags = slices.Clone(group.Tags)
	return group
}

func isDefaultSecurityGroupID(id string) bool {
	if slices.Contains(seededDefaultRuleIDs[:], id) {
		return true
	}
	switch id {
	case defaultSecurityGroupID, defaultIPv4EgressID, defaultIPv6EgressID, defaultIPv4IngressID, defaultIPv6IngressID:
		return true
	default:
		return false
	}
}
