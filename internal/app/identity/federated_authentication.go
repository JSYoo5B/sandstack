package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const projectSyncSchemaVersion = 3.0

type FederatedAuthentication struct {
	User               domain.UserRecord
	GroupIDs           []string
	IdentityProviderID string
	ProtocolID         string
}

type UnauthorizedError struct {
	Message string
}

func (e UnauthorizedError) Error() string {
	return e.Message
}

func (e UnauthorizedError) Is(target error) bool {
	return target == ErrInvalidCredentials
}

type MappedGroupNotFoundError struct {
	GroupID   string
	MappingID string
}

func (e MappedGroupNotFoundError) Error() string {
	return "Group " + e.GroupID + " returned by mapping " + e.MappingID + " was not found in the backend."
}

func (e MappedGroupNotFoundError) Is(target error) bool {
	return target == ErrUnexpected
}

type federatedUser struct {
	uniqueID string
	name     string
	domainID string
	email    any
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py#L380-L564
func (s *Service) AuthenticateFederatedUser(
	idpID, protocolID string, assertion map[string]any,
) (FederatedAuthentication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticateFederatedUserLocked(idpID, protocolID, assertion)
}

func (s *Service) authenticateFederatedUserLocked(
	idpID, protocolID string, assertion map[string]any,
) (FederatedAuthentication, error) {
	provider, err := s.enabledIdentityProvider(idpID)
	if err != nil {
		return FederatedAuthentication{}, err
	}
	mapping, mapped, groupIDs, err := s.applyFederationMapping(provider, protocolID, assertion)
	if err != nil {
		return FederatedAuthentication{}, err
	}
	if mapped.User["type"] == "local" {
		user, err := s.localMappedUser(mapped.User)
		if err != nil {
			return FederatedAuthentication{}, err
		}
		return FederatedAuthentication{User: user}, nil
	}
	prepared, err := s.prepareFederatedUser(mapped.User, provider.DomainID, assertion)
	if err != nil {
		return FederatedAuthentication{}, err
	}
	user, created, err := s.shadowFederatedUser(idpID, protocolID, prepared)
	if err != nil {
		return FederatedAuthentication{}, err
	}
	if s.verifyMappedMemberships(user.ID, idpID, groupIDs) && !created {
		s.revokeEarlierUserTokens(user.ID)
	}
	if err := s.provisionMappedProjects(mapping, mapped.Projects, user, prepared.domainID, provider); err != nil {
		return FederatedAuthentication{}, err
	}
	return FederatedAuthentication{
		User: s.withUserFederated(user), GroupIDs: groupIDs, IdentityProviderID: idpID, ProtocolID: protocolID,
	}, nil
}

// Forbidden is a Keystone SecurityError, so its reason is not in the response.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/federation/utils.py#L978-L984
func (s *Service) enabledIdentityProvider(id string) (domain.IdentityProvider, error) {
	provider, err := s.identityProvider(id)
	if err != nil {
		return domain.IdentityProvider{}, err
	}
	if !provider.Enabled {
		return domain.IdentityProvider{}, RefusedError{Message: forbiddenMessage}
	}
	return provider, nil
}

func (s *Service) applyFederationMapping(
	provider domain.IdentityProvider, protocolID string, assertion map[string]any,
) (domain.Mapping, MappedProperties, []string, error) {
	fail := func(err error) (domain.Mapping, MappedProperties, []string, error) {
		return domain.Mapping{}, MappedProperties{}, nil, err
	}
	protocol, found := s.resources.GetProtocol(provider.ID, protocolID)
	if !found {
		return fail(protocolMissing(provider.ID, protocolID))
	}
	if attribute := protocol.RemoteIDAttribute; attribute != nil && *attribute != "" && len(provider.RemoteIDs) > 0 {
		remote, present := assertion[*attribute]
		if !present {
			return fail(UnauthorizedError{Message: "Could not find Identity Provider identifier in environment"})
		}
		if text, ok := remote.(string); !ok || !slices.Contains(provider.RemoteIDs, text) {
			return fail(RefusedError{
				Message: "Incoming identity provider identifier not included among the accepted identifiers.",
			})
		}
	}
	mapping, err := s.mapping(protocol.MappingID)
	if err != nil {
		return fail(err)
	}
	mapped, err := ProcessMappingRules(mapping, assertion)
	if invalid, ok := err.(ValidationError); ok {
		return fail(UnauthorizedError{Message: invalid.Message})
	}
	if err != nil {
		return fail(err)
	}
	groupIDs, err := s.mappedGroupIDs(mapping.ID, mapped)
	if err != nil {
		return fail(err)
	}
	return mapping, mapped, groupIDs, nil
}

func (s *Service) mappedGroupIDs(mappingID string, mapped MappedProperties) ([]string, error) {
	ids := []string{}
	add := func(id string) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, raw := range mapped.GroupIDs {
		id, ok := raw.(string)
		if ok {
			_, ok = s.resources.GetGroup(id)
		}
		if !ok {
			return nil, MappedGroupNotFoundError{GroupID: pyStr(raw), MappingID: mappingID}
		}
		add(id)
	}
	for _, raw := range mapped.GroupNames {
		group, ok := raw.(map[string]any)
		if !ok {
			return nil, ErrUnexpected
		}
		namespace, ok := group["domain"].(map[string]any)
		if !ok {
			return nil, ErrUnexpected
		}
		domainID, err := s.mappedDomainID(namespace, pyTruthy(namespace["id"]))
		if err != nil {
			return nil, err
		}
		name, ok := group["name"].(string)
		if !ok {
			continue
		}
		if record, found := s.resources.FindGroup(domainID, name); found {
			add(record.ID)
		}
	}
	return ids, nil
}

func (s *Service) mappedDomainID(namespace map[string]any, useID bool) (string, error) {
	if useID {
		id, ok := namespace["id"].(string)
		if !ok {
			return "", ErrUnexpected
		}
		return id, nil
	}
	name, ok := namespace["name"].(string)
	if !ok {
		return "", ErrUnexpected
	}
	record, found := s.resources.FindDomain(name)
	if !found {
		return "", NotFoundError{Kind: "domain", ID: name}
	}
	return record.ID, nil
}

func (s *Service) declaredDomainID(owner map[string]any, fallback string) (string, error) {
	value, declared := owner["domain"]
	if !declared {
		return fallback, nil
	}
	namespace, ok := value.(map[string]any)
	if !ok {
		return "", ErrUnexpected
	}
	_, hasID := namespace["id"]
	return s.mappedDomainID(namespace, hasID)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py#L606-L677
func (s *Service) prepareFederatedUser(
	user map[string]any, providerDomainID string, assertion map[string]any,
) (federatedUser, error) {
	id, name := user["id"], user["name"]
	if !pyTruthy(name) {
		name = assertion["REMOTE_USER"]
	}
	if !pyTruthy(id) && !pyTruthy(name) {
		return federatedUser{}, UnauthorizedError{Message: "Could not map user while setting ephemeral user " +
			"identity. Either mapping rules must specify user id/name or REMOTE_USER environment variable " +
			"must be set."}
	}
	if !pyTruthy(name) {
		name = id
	} else if !pyTruthy(id) {
		id = name
	}
	uniqueID, idText := id.(string)
	displayName, nameText := name.(string)
	if !idText || !nameText {
		return federatedUser{}, ErrUnexpected
	}
	domainID, err := s.declaredDomainID(user, providerDomainID)
	if err != nil {
		return federatedUser{}, err
	}
	return federatedUser{
		uniqueID: pyQuote(uniqueID), name: displayName, domainID: domainID, email: user["email"],
	}, nil
}

func pyQuote(value string) string {
	var quoted strings.Builder
	for _, b := range []byte(value) {
		if 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || strings.IndexByte("_.-~/", b) >= 0 {
			quoted.WriteByte(b)
		} else {
			fmt.Fprintf(&quoted, "%%%02X", b)
		}
	}
	return quoted.String()
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1731-L1830
func (s *Service) shadowFederatedUser(
	idpID, protocolID string, mapped federatedUser,
) (user domain.UserRecord, created bool, err error) {
	if err := validateFederationColumn("unique_id", mapped.uniqueID, 255); err != nil {
		return domain.UserRecord{}, false, err
	}
	if err := validateFederationColumn("display_name", mapped.name, 255); err != nil {
		return domain.UserRecord{}, false, err
	}
	now := s.now()
	rows := s.resources.ListFederatedAssociations()
	index := slices.IndexFunc(rows, func(row domain.UserFederatedAssociation) bool {
		return row.IdentityProviderID == idpID && row.ProtocolID == protocolID && row.UniqueID == mapped.uniqueID
	})
	if index >= 0 {
		s.resources.UpdateFederatedDisplayName(idpID, protocolID, mapped.uniqueID, mapped.name)
		user, found := s.resources.GetUser(rows[index].UserID)
		if !found {
			return domain.UserRecord{}, false, ErrUnexpected
		}
		if pyTruthy(mapped.email) {
			if user.Extra == nil {
				user.Extra = domain.Attributes{}
			}
			user.Extra["email"] = mapped.email
		}
		user.LastActiveAt = &now
		s.resources.UpdateUser(user)
		return user, false, nil
	}

	digest := sha256.Sum256([]byte(mapped.domainID + "user" + mapped.uniqueID))
	user = domain.UserRecord{
		ID: hex.EncodeToString(digest[:]), Name: mapped.name, DomainID: mapped.domainID, Enabled: true,
		Options: domain.Attributes{}, Extra: domain.Attributes{}, CreatedAt: now, LastActiveAt: &now, Shadow: true,
	}
	if pyTruthy(mapped.email) {
		user.Extra["email"] = mapped.email
	}
	conflict := ConflictError{Kind: "federated_user", Details: "Duplicate entry"}
	if !s.resources.CreateUser(user) {
		return domain.UserRecord{}, false, conflict
	}
	if !s.resources.CreateUserFederatedAssociation(domain.UserFederatedAssociation{
		UserID: user.ID, IdentityProviderID: idpID, ProtocolID: protocolID,
		UniqueID: mapped.uniqueID, DisplayName: mapped.name,
	}) {
		return domain.UserRecord{}, false, conflict
	}
	return user, true, nil
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/shadow_backends/sql.py#L233-L288
func (s *Service) verifyMappedMemberships(userID, idpID string, groupIDs []string) bool {
	membershipProvider := idpID
	if rows := s.resources.ListUserFederatedAssociations(userID); len(rows) > 0 {
		membershipProvider = rows[0].IdentityProviderID
	}
	now := s.now()
	changed := false
	for _, groupID := range groupIDs {
		if s.resources.VerifyExpiringMembership(domain.ExpiringMembership{
			GroupID: groupID, UserID: userID, IdentityProviderID: membershipProvider, LastVerified: now,
		}) {
			changed = true
		}
	}
	return s.resources.RemoveStaleExpiringMemberships(userID, idpID, groupIDs) || changed
}

// Tokens issued in the current second survive a membership change.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L1270-L1293
func (s *Service) revokeEarlierUserTokens(userID string) {
	second := s.now().UTC().Truncate(time.Second)
	s.store.RemoveUserIssuedBefore(userID, second)
	s.emitRevocation(domain.RevocationEvent{UserID: &userID, IssuedBefore: second.Add(-time.Second)})
}

type mappedProject struct {
	name     string
	domainID string
	roleIDs  []string
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py#L121-L424
func (s *Service) provisionMappedProjects(
	mapping domain.Mapping, raw []any, user domain.UserRecord, userDomainID string,
	provider domain.IdentityProvider,
) error {
	projects, err := s.validateMappedProjects(raw, userDomainID, provider)
	if err != nil {
		return err
	}
	var assignedProjects []string
	assigned := map[string][]string{}
	for _, assignment := range s.assignmentGraph().Assignments {
		if assignment.ActorKind != domain.ActorUser || assignment.ActorID != user.ID ||
			assignment.TargetKind != domain.TargetProject {
			continue
		}
		if _, seen := assigned[assignment.TargetID]; !seen {
			assignedProjects = append(assignedProjects, assignment.TargetID)
		}
		assigned[assignment.TargetID] = append(assigned[assignment.TargetID], assignment.RoleID)
	}
	version, _ := strconv.ParseFloat(mapping.SchemaVersion, 64)
	synchronize := version >= projectSyncSchemaVersion

	processed := map[string]bool{}
	for _, mappedProject := range projects {
		project, err := s.createOrShowMappedProject(mappedProject)
		if err != nil {
			return err
		}
		processed[project.ID] = true
		pending := slices.Clone(mappedProject.roleIDs)
		for _, roleID := range assigned[project.ID] {
			if i := slices.Index(pending, roleID); i >= 0 {
				pending = slices.Delete(pending, i, i+1)
			} else if synchronize {
				if err := s.removeMappedGrant(project.ID, user.ID, roleID); err != nil {
					return err
				}
			}
		}
		for _, roleID := range pending {
			role, err := s.grantRole(roleID)
			if err != nil {
				return err
			}
			if role.DomainID != "" && role.DomainID != project.DomainID {
				return domainSpecificRoleMismatch(role.ID, "Project", project.ID)
			}
			s.resources.AddAssignment(Grant{ProjectID: project.ID, UserID: user.ID}.assignment(roleID))
		}
	}
	if !synchronize {
		return nil
	}
	for _, projectID := range assignedProjects {
		if processed[projectID] {
			continue
		}
		for _, roleID := range assigned[projectID] {
			if err := s.removeMappedGrant(projectID, user.ID, roleID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) removeMappedGrant(projectID, userID, roleID string) error {
	grant := Grant{ProjectID: projectID, UserID: userID, RoleID: roleID}
	if !s.resources.RemoveAssignment(grant.assignment(roleID)) {
		return grant.assignmentNotFound()
	}
	return nil
}

func (s *Service) validateMappedProjects(
	raw []any, userDomainID string, provider domain.IdentityProvider,
) ([]mappedProject, error) {
	existing := map[string]domain.RoleRecord{}
	for _, role := range s.resources.ListRoles() {
		existing[role.Name] = role
	}
	entries := make([]map[string]any, len(raw))
	projects := make([]mappedProject, len(raw))
	for i, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, ErrUnexpected
		}
		entries[i] = entry
		roles, ok := entry["roles"].([]any)
		if !ok {
			return nil, ErrUnexpected
		}
		for _, value := range roles {
			selector, _ := value.(map[string]any)
			name, ok := selector["name"].(string)
			if !ok {
				return nil, ErrUnexpected
			}
			role, found := existing[name]
			if !found {
				return nil, NotFoundError{Kind: "role", ID: name}
			}
			if role.DomainID != "" && role.DomainID != userDomainID {
				return nil, RefusedError{Message: fmt.Sprintf(
					"role: %s must be within the same domain as the identity provider: %s.", name, provider.ID)}
			}
			projects[i].roleIDs = append(projects[i].roleIDs, role.ID)
		}
	}
	for i, entry := range entries {
		domainID, err := s.declaredDomainID(entry, provider.DomainID)
		if err != nil {
			return nil, err
		}
		name, ok := entry["name"].(string)
		if !ok {
			return nil, ErrUnexpected
		}
		projects[i].name, projects[i].domainID = name, domainID
	}
	return projects, nil
}

func (s *Service) createOrShowMappedProject(mapped mappedProject) (domain.ProjectRecord, error) {
	if project, found := s.resources.FindProject(mapped.domainID, mapped.name); found {
		return project, nil
	}
	if _, found := s.resources.GetDomain(mapped.domainID); !found {
		return domain.ProjectRecord{}, NotFoundError{Kind: "domain", ID: mapped.domainID}
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.ProjectRecord{}, err
	}
	description := ""
	project := domain.ProjectRecord{
		ID: id, Name: strings.TrimSpace(mapped.name), DomainID: mapped.domainID, ParentID: mapped.domainID,
		Description: &description, Enabled: true, Tags: []string{}, Options: domain.Attributes{},
		Extra: domain.Attributes{},
	}
	if err := s.checkProjectPlacement(project); err != nil {
		return domain.ProjectRecord{}, err
	}
	if !s.resources.CreateProject(project) {
		return domain.ProjectRecord{}, ConflictError{Kind: "project", Details: fmt.Sprintf(
			"it is not permitted to have two projects with either the same name or same id in the same domain: "+
				"name is %s, project id %s", project.Name, project.ID)}
	}
	return project, nil
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/core.py#L113-L209
func (s *Service) localMappedUser(info map[string]any) (domain.UserRecord, error) {
	fail := func(err error) (domain.UserRecord, error) { return domain.UserRecord{}, err }
	id, name := info["id"], info["name"]
	if !pyTruthy(id) && !pyTruthy(name) {
		return fail(missingAttribute("id or name", "user"))
	}
	var user domain.UserRecord
	var found bool
	if pyTruthy(name) {
		value, declared := info["domain"]
		if !declared {
			return fail(missingAttribute("domain", "user"))
		}
		namespace, err := s.localMappedDomain(value)
		if err != nil {
			return fail(err)
		}
		text, ok := name.(string)
		if !ok {
			return fail(ErrUnexpected)
		}
		user, found = s.resources.FindUser(namespace.ID, text)
	} else {
		text, ok := id.(string)
		if !ok {
			return fail(ErrUnexpected)
		}
		user, found = s.resources.GetUser(text)
	}
	if !found {
		return fail(UnauthorizedError{Message: "local user was not found"})
	}
	namespace, found := s.resources.GetDomain(user.DomainID)
	if !found {
		return fail(NotFoundError{Kind: "domain", ID: user.DomainID})
	}
	if !namespace.Enabled || !user.Enabled {
		return fail(UnauthorizedError{Message: "local user or domain is disabled"})
	}
	return user, nil
}

func (s *Service) localMappedDomain(value any) (domain.DomainRecord, error) {
	fail := func(err error) (domain.DomainRecord, error) { return domain.DomainRecord{}, err }
	info, ok := value.(map[string]any)
	if !ok {
		return fail(ErrUnexpected)
	}
	id, name := info["id"], info["name"]
	if !pyTruthy(id) && !pyTruthy(name) {
		return fail(missingAttribute("id or name", "domain"))
	}
	var record domain.DomainRecord
	var found bool
	if pyTruthy(name) {
		text, _ := name.(string)
		record, found = s.resources.FindDomain(text)
	} else {
		text, _ := id.(string)
		record, found = s.resources.GetDomain(text)
	}
	if !found {
		return fail(UnauthorizedError{Message: "local user domain was not found"})
	}
	if !record.Enabled {
		return fail(UnauthorizedError{Message: "local user domain is disabled"})
	}
	return record, nil
}

func missingAttribute(attribute, target string) error {
	return ValidationError{Message: "Expecting to find " + attribute + " in " + target + ". The server could not " +
		"comply with the request since it is either malformed or otherwise incorrect. The client is assumed " +
		"to be in error."}
}
