package identity

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const federatedDomainName = "federated"

var explicitDomainID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type DomainNameMatch struct {
	Comparator    string
	Value         string
	CaseSensitive bool
}

type DomainFilter struct {
	Names       []string
	Enabled     []string
	NameMatches []DomainNameMatch
	Inexact     []ListFilter
}

func (s *Service) ListDomains(
	token string, filter DomainFilter, paging PageRequest,
) ([]domain.DomainRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	request := PolicyRequest{Action: "identity:list_domains", Filters: filter.values()}
	if current.domain != nil {
		request.Target = map[string]any{"domain": map[string]any{"id": current.domain.ID}}
	}
	if err := s.enforce(current, request); err != nil {
		return nil, ListPage{}, err
	}
	limit, err := parseListLimit(paging.Limit)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.checkProjectMarker(paging.Marker); err != nil {
		return nil, ListPage{}, err
	}
	stored, deferred := filter.split()
	domains := slices.DeleteFunc(s.resources.ListDomains(), func(record domain.DomainRecord) bool {
		return !stored.matches(record)
	})
	domains, page := driverPage(domains, domainID, paging.Marker, limit)
	domains = slices.DeleteFunc(domains, func(record domain.DomainRecord) bool {
		return !deferred.matches(record) || (current.domain != nil && record.ID != current.domain.ID)
	})
	if domains, err = filterByController(domains, deferredFilters(filter.Inexact), domainListAttributes); err != nil {
		return nil, ListPage{}, err
	}
	if domains == nil {
		domains = []domain.DomainRecord{}
	}
	return domains, page, nil
}

func (s *Service) CreateDomain(token string, request map[string]any) (domain.DomainRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.DomainRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:create_domain", Body: request}); err != nil {
		return domain.DomainRecord{}, err
	}
	body, _ := request["domain"].(map[string]any)
	var id string
	if explicit, given := body["explicit_domain_id"].(string); given {
		if !explicitDomainID.MatchString(explicit) {
			return domain.DomainRecord{}, ValidationError{Message: "Domain ID does not conform to required UUID format."}
		}
		id = explicit
	} else if id, err = s.newResourceID(); err != nil {
		return domain.DomainRecord{}, err
	}

	description := ""
	record := domain.DomainRecord{
		ID: id, Description: &description, Enabled: true, Tags: []string{}, Options: domain.Attributes{},
		Extra: domain.Attributes{},
	}
	for key, value := range body {
		if key == "explicit_domain_id" {
			continue
		}
		applyDomainAttribute(&record, normalizeDomainKey(key), value)
	}
	if federatedDomain(record.Name) {
		return domain.DomainRecord{}, ErrUnexpected
	}
	if !s.resources.CreateDomain(record) {
		return domain.DomainRecord{}, domainNameConflict(record.Name)
	}
	created, _ := s.resources.GetDomain(record.ID)
	return created, nil
}

func (s *Service) UpdateDomain(token, domainID string, request map[string]any) (domain.DomainRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.DomainRecord{}, err
	}
	if _, found := s.resources.GetDomain(domainID); !found {
		return domain.DomainRecord{}, NotFoundError{Kind: "domain", ID: domainID}
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:update_domain",
		PathParams: map[string]string{"domain_id": domainID},
		Body:       request,
	}); err != nil {
		return domain.DomainRecord{}, err
	}
	record, _ := s.resources.GetDomain(domainID)
	body, _ := request["domain"].(map[string]any)
	if name, _ := body["name"].(string); federatedDomain(name) {
		return domain.DomainRecord{}, ErrUnexpected
	}
	changes := map[string]any{}
	for key, value := range body {
		switch key {
		case "domain_id", "parent_id", "is_domain":
		case "enabled":
			if value != nil {
				changes[key] = value
			}
		default:
			changes[key] = value
		}
	}
	if record.Immutable() && !unsetsImmutable(changes) {
		return domain.DomainRecord{}, RefusedError{Message: "Unable to update immutable domain resource: `" +
			domainID + ". Set resource option \"immutable\" to false first."}
	}
	for key, value := range changes {
		applyDomainAttribute(&record, key, value)
	}
	if !s.resources.UpdateDomain(record) {
		return domain.DomainRecord{}, domainNameConflict(record.Name)
	}
	updated, _ := s.resources.GetDomain(domainID)
	return updated, nil
}

func (s *Service) DeleteDomain(token, domainID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	if _, found := s.resources.GetDomain(domainID); !found {
		return NotFoundError{Kind: "domain", ID: domainID}
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:delete_domain",
		PathParams: map[string]string{"domain_id": domainID},
	}); err != nil {
		return err
	}
	project, _ := s.resources.GetProject(domainID)
	if project.Immutable() {
		return RefusedError{Message: "Unable to delete immutable domain resource: `" + domainID +
			". Set resource option \"immutable\" to false first."}
	}
	if project.Enabled {
		return RefusedError{Message: "Cannot delete a domain that is enabled, please disable it first."}
	}
	return s.purgeDomain(domainID)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L941-L988
func (s *Service) refuseImmutableDomainProject(domainID string) error {
	var order []domain.ProjectRecord
	var visit func(parentID string)
	projects := s.resources.ListProjects()
	visit = func(parentID string) {
		for _, project := range projects {
			if !project.IsDomain && project.DomainID == domainID && project.ParentID == parentID {
				visit(project.ID)
				order = append(order, project)
			}
		}
	}
	visit(domainID)
	blocked := slices.IndexFunc(order, domain.ProjectRecord.Immutable)
	if blocked < 0 {
		return nil
	}
	for _, project := range order[:blocked] {
		s.resources.DeleteProject(project.ID)
		s.purgeProjectDelegations(project.ID)
		s.emitRevocation(domain.RevocationEvent{ProjectID: &project.ID})
	}
	return RefusedError{Message: "Unable to delete immutable project resource: `" + order[blocked].ID +
		". Set resource option \"immutable\" to false first."}
}

func (s *Service) purgeDomain(domainID string) error {
	if err := s.refuseImmutableDomainProject(domainID); err != nil {
		return err
	}
	var projectIDs, userIDs []string
	var groupMemberIDs []string
	actors := map[string]bool{}
	graph := s.assignmentGraph()
	for _, project := range s.resources.ListProjects() {
		if !project.IsDomain && project.DomainID == domainID {
			projectIDs = append(projectIDs, project.ID)
		}
	}
	for _, user := range s.resources.ListUsers() {
		if user.DomainID == domainID {
			userIDs = append(userIDs, user.ID)
			actors[string(domain.ActorUser)+":"+user.ID] = true
		}
	}
	for _, group := range s.resources.ListGroups() {
		if group.DomainID == domainID {
			actors[string(domain.ActorGroup)+":"+group.ID] = true
			// Native domain cleanup deletes projects before groups. Project
			// grants already removed by that cleanup cannot trigger a group
			// member event; domain and system grants still can.
			assignments := graph.Direct(domain.AssignmentFilter{GroupID: group.ID})
			for _, assignment := range assignments {
				if assignment.TargetKind == domain.TargetProject && slices.Contains(projectIDs, assignment.TargetID) {
					continue
				}
				for _, member := range s.resources.ListGroupMembers(group.ID) {
					groupMemberIDs = append(groupMemberIDs, member.ID)
				}
				break
			}
		}
	}
	for _, assignment := range graph.Assignments {
		if assignment.System() && actors[string(assignment.ActorKind)+":"+assignment.ActorID] {
			s.resources.RemoveAssignment(assignment)
		}
	}
	s.resources.DeleteDomain(domainID)
	for _, projectID := range projectIDs {
		s.emitRevocation(domain.RevocationEvent{ProjectID: &projectID})
	}
	for _, userID := range groupMemberIDs {
		s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	}
	for _, userID := range userIDs {
		s.store.RemoveUser(userID)
		s.purgeUserDelegations(userID)
		s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	}
	for _, projectID := range projectIDs {
		s.purgeProjectDelegations(projectID)
	}
	s.emitRevocation(domain.RevocationEvent{ProjectID: &domainID})
	return nil
}

func applyDomainAttribute(record *domain.DomainRecord, key string, value any) {
	switch key {
	case "id", "domain_id", "parent_id", "is_domain", "links":
	case "name":
		name, _ := value.(string)
		record.Name = pythontext.TrimSpace(name)
	case "description":
		record.Description = nil
		if given, ok := value.(string); ok {
			record.Description = &given
		}
	case "enabled":
		record.Enabled = boolValue(value, true)
	case "tags":
		record.Tags = []string{}
		items, _ := value.([]any)
		for _, tag := range items {
			if text, ok := tag.(string); ok {
				record.Tags = append(record.Tags, text)
			}
		}
	case "options":
		record.Options = mergeOptions(record.Options, value)
	default:
		if record.Extra == nil {
			record.Extra = domain.Attributes{}
		}
		record.Extra[key] = value
	}
}

func mergeOptions(current domain.Attributes, value any) domain.Attributes {
	merged := current.Clone()
	if merged == nil {
		merged = domain.Attributes{}
	}
	given, _ := value.(map[string]any)
	for key, option := range given {
		if option == nil {
			delete(merged, key)
			continue
		}
		merged[key] = option
	}
	return merged
}

func unsetsImmutable(changes map[string]any) bool {
	if len(changes) != 1 {
		return false
	}
	options, _ := changes["options"].(map[string]any)
	value, present := options[domain.ImmutableOption]
	return present && (value == nil || value == false)
}

func normalizeDomainKey(key string) string {
	return strings.NewReplacer(":", "_", "-", "_").Replace(key)
}

func federatedDomain(name string) bool {
	return strings.ToLower(name) == federatedDomainName
}

func domainNameConflict(name string) error {
	return ConflictError{Kind: "project", Details: "it is not permitted to have two projects acting as domains " +
		"with the same name: " + name}
}

func sortDomains(domains []domain.DomainRecord) {
	slices.SortFunc(domains, func(a, b domain.DomainRecord) int { return strings.Compare(a.ID, b.ID) })
}

// SQL cannot satisfy case sensitive inexact filters, so they apply after the page.
func (f DomainFilter) split() (stored, deferred DomainFilter) {
	stored = DomainFilter{Names: f.Names, Enabled: f.Enabled, Inexact: f.Inexact}
	for _, match := range f.NameMatches {
		if match.CaseSensitive {
			deferred.NameMatches = append(deferred.NameMatches, match)
		} else {
			stored.NameMatches = append(stored.NameMatches, match)
		}
	}
	return stored, deferred
}

func domainID(record domain.DomainRecord) string { return record.ID }

func (f DomainFilter) values() map[string]string {
	values := map[string]string{}
	if len(f.Names) > 0 {
		values["name"] = f.Names[0]
	}
	if len(f.Enabled) > 0 {
		values["enabled"] = f.Enabled[0]
	}
	return values
}

func (f DomainFilter) matches(record domain.DomainRecord) bool {
	for _, name := range f.Names {
		if name != record.Name {
			return false
		}
	}
	for _, enabled := range f.Enabled {
		if falseString(enabled) == record.Enabled {
			return false
		}
	}
	for _, match := range f.NameMatches {
		if !match.matches(record.Name) {
			return false
		}
	}
	return matchStoredFilters(f.Inexact, domainListAttributes(record), nil)
}

func domainListAttributes(record domain.DomainRecord) map[string]any {
	return map[string]any{"enabled": record.Enabled}
}

func (m DomainNameMatch) matches(name string) bool {
	value := m.Value
	if !m.CaseSensitive {
		value, name = strings.ToLower(value), strings.ToLower(name)
	}
	switch m.Comparator {
	case "contains":
		return strings.Contains(name, value)
	case "startswith":
		return strings.HasPrefix(name, value)
	case "endswith":
		return strings.HasSuffix(name, value)
	}
	return true
}
