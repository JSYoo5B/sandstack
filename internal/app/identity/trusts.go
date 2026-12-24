package identity

import (
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

const (
	forbiddenMessage          = "You are not authorized to perform the requested action."
	expirationInPastMessage   = "The 'expires_at' must not be before now." + clientErrorSuffix
	delegatedTrustAction      = "Delegated tokens cannot manage trusts."
	trustRoleRequiredAction   = "At least one role should be specified"
	trustorMismatchAction     = "The authenticated user should match the trustor"
	redelegationRemainingUses = "remaining_uses must not be set if redelegation is allowed"
)

type TrustRepository interface {
	CreateTrust(record domain.TrustRecord) bool
	GetTrust(id string) (domain.TrustRecord, bool)
	ListTrusts() []domain.TrustRecord
	UpdateTrust(record domain.TrustRecord) bool
	DeleteTrust(id string) bool
}

type Trust struct {
	domain.TrustRecord
	Roles []domain.RoleRecord
}

type TrustFilter struct {
	Present       bool
	TrustorUserID string
	TrusteeUserID string
}

func forbiddenAction(action string) RefusedError {
	return RefusedError{Message: "You are not authorized to perform the requested action: " + action + "."}
}

func (s *Service) CreateTrust(token string, request map[string]any) (Trust, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return Trust{}, err
	}
	body, _ := request["trust"].(map[string]any)
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_trust",
		Target: map[string]any{"trust": body},
		Body:   request,
	}); err != nil {
		return Trust{}, err
	}
	if current.delegatedMethod() {
		return Trust{}, forbiddenAction(delegatedTrustAction)
	}
	projectID, _ := body["project_id"].(string)
	requestedRoles, _ := body["roles"].([]any)
	if projectID != "" && len(requestedRoles) == 0 {
		return Trust{}, forbiddenAction(trustRoleRequiredAction)
	}
	trustorID, _ := body["trustor_user_id"].(string)
	if current.userID() != trustorID {
		return Trust{}, forbiddenAction(trustorMismatchAction)
	}
	trusteeID, _ := body["trustee_user_id"].(string)
	if _, found := s.resources.GetUser(trusteeID); !found {
		return Trust{}, NotFoundError{Kind: "user", ID: trusteeID}
	}
	roleIDs, err := s.trustRoleIDs(requestedRoles)
	if err != nil {
		return Trust{}, err
	}
	if err := s.requireTrustorRoles(body, roleIDs); err != nil {
		return Trust{}, err
	}
	trust := domain.TrustRecord{
		TrustorUserID: trustorID,
		TrusteeUserID: trusteeID,
		ProjectID:     projectID,
		RoleIDs:       roleIDs,
		Extra:         domain.Attributes{},
	}
	trust.Impersonation, _ = body["impersonation"].(bool)
	if raw, ok := body["expires_at"].(string); ok {
		expiresAt, err := s.parseExpiration(raw)
		if err != nil {
			return Trust{}, err
		}
		trust.ExpiresAt = &expiresAt
	}
	if remaining, ok := integerValue(body["remaining_uses"]); ok {
		trust.RemainingUses = &remaining
	}
	for key, value := range body {
		key = strings.NewReplacer(":", "_", "-", "_").Replace(key)
		switch key {
		case "id", "trustor_user_id", "trustee_user_id", "project_id", "impersonation", "expires_at",
			"remaining_uses", "roles", "allow_redelegation", "redelegation_count", "redelegated_trust_id",
			"deleted_at", "links":
		default:
			trust.Extra[key] = value
		}
	}
	if trust.ID, err = s.newResourceID(); err != nil {
		return Trust{}, err
	}
	var parent *domain.TrustRecord
	if current.trust != nil {
		found, err := s.usableTrust(current.trust.ID)
		if err != nil {
			return Trust{}, err
		}
		parent = &found
	}
	allow, _ := body["allow_redelegation"].(bool)
	requested, hasCount := integerValue(body["redelegation_count"])
	if err := s.applyRedelegation(&trust, parent, allow, requested, hasCount); err != nil {
		return Trust{}, err
	}
	count, sent := body["redelegation_count"]
	trust.RedelegationNull = sent && count == nil && allow
	if repeatsValue(trust.RoleIDs) || !s.resources.CreateTrust(trust) {
		return Trust{}, ConflictError{Kind: "trust", Details: "Duplicate entry found with ID " + trust.ID}
	}
	return s.trustView(trust), nil
}

func (s *Service) applyRedelegation(
	trust *domain.TrustRecord, parent *domain.TrustRecord, allow bool, requested int, hasCount bool,
) error {
	redelegatable := allow && (!hasCount || requested != 0)
	if !redelegatable {
		trust.RedelegationCount, requested, hasCount = 0, 0, true
		if trust.RemainingUses != nil && *trust.RemainingUses <= 0 {
			return ValidationError{Message: "remaining_uses must be a positive integer or null."}
		}
	} else {
		if hasCount && requested > domain.MaxRedelegationCount {
			return RefusedError{Message: forbiddenMessage}
		}
		if trust.RemainingUses != nil {
			return ValidationError{Message: redelegationRemainingUses}
		}
	}
	if parent == nil {
		if redelegatable {
			trust.RedelegationCount = domain.MaxRedelegationCount
			if hasCount {
				trust.RedelegationCount = requested
			}
		}
		return nil
	}
	if parent.RedelegationNull {
		return ErrUnexpected
	}
	trust.RedelegatedTrustID = parent.ID
	remaining := parent.RedelegationCount - 1
	if redelegatable && hasCount && requested != 0 && requested != remaining {
		return RefusedError{Message: forbiddenMessage}
	}
	if redelegatable {
		trust.RedelegationCount = remaining
	}
	for _, ancestor := range s.trustPedigree(*parent) {
		if err := validateRedelegation(ancestor, trust); err != nil {
			return err
		}
	}
	return nil
}

func repeatsValue(values []string) bool {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return len(slices.Compact(sorted)) != len(values)
}

func validateRedelegation(parent domain.TrustRecord, child *domain.TrustRecord) error {
	if parent.RedelegationCount <= 0 || parent.RedelegationCount > domain.MaxRedelegationCount {
		return RefusedError{Message: forbiddenMessage}
	}
	if child.RemainingUses != nil {
		return RefusedError{Message: forbiddenMessage}
	}
	switch {
	case child.ExpiresAt != nil && parent.ExpiresAt == nil:
		return ErrUnexpected
	case child.ExpiresAt != nil && parent.ExpiresAt.Before(*child.ExpiresAt):
		return RefusedError{Message: forbiddenMessage}
	case child.ExpiresAt == nil && parent.ExpiresAt != nil:
		expiresAt := *parent.ExpiresAt
		child.ExpiresAt = &expiresAt
	}
	for _, roleID := range child.RoleIDs {
		if !slices.Contains(parent.RoleIDs, roleID) {
			return RefusedError{Message: forbiddenMessage}
		}
	}
	if !parent.Impersonation && child.Impersonation {
		return RefusedError{Message: forbiddenMessage}
	}
	return nil
}

func (s *Service) trustRoleIDs(requested []any) ([]string, error) {
	var ids []string
	for _, item := range requested {
		selector, _ := item.(map[string]any)
		if id, ok := selector["id"].(string); ok {
			ids = append(ids, id)
			continue
		}
		name, _ := selector["name"].(string)
		id, err := s.uniqueRoleID(name)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (s *Service) uniqueRoleID(name string) (string, error) {
	var ids []string
	for _, role := range s.resources.ListRoles() {
		if role.Name == name {
			ids = append(ids, role.ID)
		}
	}
	switch len(ids) {
	case 0:
		return "", UnknownRoleError{Name: name}
	case 1:
		return ids[0], nil
	}
	return "", ValidationError{Message: "There are multiple role entities named '" + name +
		"'. Please use ID instead of names to resolve the ambiguity."}
}

func (s *Service) requireTrustorRoles(body map[string]any, roleIDs []string) error {
	trustorID, _ := body["trustor_user_id"].(string)
	projectID, _ := body["project_id"].(string)
	originalProjectID := projectID
	parentID, _ := body["redelegated_trust_id"].(string)
	for parentID != "" {
		parent, found := s.resources.GetTrust(parentID)
		if !found || parent.Expired(s.now()) || parent.Exhausted() {
			return NotFoundError{Kind: "trust", ID: parentID}
		}
		trustorID, originalProjectID, parentID = parent.TrustorUserID, parent.ProjectID, parent.RedelegatedTrustID
	}
	var held []string
	if projectID != "" {
		if _, found := s.resources.GetProject(projectID); !found {
			return NotFoundError{Kind: "project", ID: projectID}
		}
		held = s.trustorRoleIDs(trustorID, originalProjectID)
	}
	for _, roleID := range roleIDs {
		if !slices.Contains(held, roleID) {
			return NotFoundError{Kind: "role", ID: roleID}
		}
	}
	return nil
}

func (s *Service) trustorRoleIDs(trustorID, projectID string) []string {
	var ids []string
	for _, ref := range s.assignmentGraph().Effective(domain.AssignmentFilter{
		UserID: trustorID, ProjectID: projectID, KeepDomainRoles: true,
	}) {
		if !slices.Contains(ids, ref.RoleID) {
			ids = append(ids, ref.RoleID)
		}
	}
	return ids
}

func (s *Service) parseExpiration(value string) (time.Time, error) {
	if !strings.HasSuffix(value, "Z") {
		value += "Z"
	}
	expiresAt, err := isotime.Parse(value)
	if err != nil {
		return time.Time{}, ValidationError{Message: timestampFormatMessage}
	}
	if expiresAt.Before(s.now()) {
		return time.Time{}, ValidationError{Message: expirationInPastMessage}
	}
	return expiresAt, nil
}

func integerValue(value any) (int, bool) {
	switch number := value.(type) {
	case int64:
		return int(number), true
	case float64:
		return int(number), true
	case int:
		return number, true
	}
	return 0, false
}

func (s *Service) ListTrusts(token string, filter TrustFilter) ([]domain.TrustRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	request := PolicyRequest{Action: "identity:list_trusts"}
	switch {
	case filter.TrustorUserID != "":
		request = PolicyRequest{
			Action: "identity:list_trusts_for_trustor",
			Target: map[string]any{"trust": map[string]any{"trustor_user_id": filter.TrustorUserID}},
		}
	case filter.TrusteeUserID != "":
		request = PolicyRequest{
			Action: "identity:list_trusts_for_trustee",
			Target: map[string]any{"trust": map[string]any{"trustee_user_id": filter.TrusteeUserID}},
		}
	}
	if err := s.enforce(current, request); err != nil {
		return nil, err
	}
	if current.delegatedMethod() {
		return nil, forbiddenAction(delegatedTrustAction)
	}
	trusts := []domain.TrustRecord{}
	for _, trust := range s.resources.ListTrusts() {
		switch {
		case !filter.Present,
			filter.TrustorUserID != "" && trust.TrustorUserID == filter.TrustorUserID,
			filter.TrustorUserID == "" && filter.TrusteeUserID != "" && trust.TrusteeUserID == filter.TrusteeUserID:
			trusts = append(trusts, trust)
		}
	}
	return trusts, nil
}

func (s *Service) GetTrust(token, trustID string) (Trust, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trust, err := s.authorizeTrust(token, trustID, "identity:get_trust")
	if err != nil {
		return Trust{}, err
	}
	return s.trustView(trust), nil
}

func (s *Service) ListTrustRoles(token, trustID string) ([]domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trust, err := s.authorizeTrust(token, trustID, "identity:list_roles_for_trust")
	if err != nil {
		return nil, err
	}
	return s.trustView(trust).Roles, nil
}

func (s *Service) GetTrustRole(token, trustID, roleID string) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	trust, err := s.authorizeTrust(token, trustID, "identity:get_role_for_trust")
	if err != nil {
		return domain.RoleRecord{}, err
	}
	for _, role := range s.trustView(trust).Roles {
		if role.ID == roleID {
			return role, nil
		}
	}
	return domain.RoleRecord{}, NotFoundError{Kind: "role", ID: roleID}
}

func (s *Service) DeleteTrust(token, trustID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	trust, err := s.authorizeTrust(token, trustID, "identity:delete_trust")
	if err != nil {
		return err
	}
	s.deleteTrust(trust)
	return nil
}

func (s *Service) deleteTrust(trust domain.TrustRecord) {
	for _, child := range s.resources.ListTrusts() {
		if child.TrustorUserID == trust.TrustorUserID && child.RedelegatedTrustID == trust.ID {
			s.deleteTrust(child)
		}
	}
	s.resources.DeleteTrust(trust.ID)
	s.emitRevocation(domain.RevocationEvent{TrustID: &trust.ID})
}

func (s *Service) authorizeTrust(token, trustID, action string) (domain.TrustRecord, error) {
	current, err := s.session(token)
	if err != nil {
		return domain.TrustRecord{}, err
	}
	trust, err := s.usableTrust(trustID)
	if err != nil {
		return domain.TrustRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"trust_id": trustID},
		Target:     map[string]any{"trust": TrustTarget(trust)},
	}); err != nil {
		return domain.TrustRecord{}, err
	}
	if current.delegatedMethod() {
		return domain.TrustRecord{}, forbiddenAction(delegatedTrustAction)
	}
	return trust, nil
}

func (s *Service) usableTrust(trustID string) (domain.TrustRecord, error) {
	trust, found := s.resources.GetTrust(trustID)
	if !found || trust.Expired(s.now()) || trust.Exhausted() {
		return domain.TrustRecord{}, NotFoundError{Kind: "trust", ID: trustID}
	}
	if err := s.validatePedigree(trust); err != nil {
		return domain.TrustRecord{}, err
	}
	return trust, nil
}

func (s *Service) validatePedigree(trust domain.TrustRecord) error {
	if trust.RedelegatedTrustID == "" {
		return nil
	}
	chain := s.trustPedigree(trust)
	for i := 1; i < len(chain); i++ {
		child := chain[i-1].Clone()
		if err := validateRedelegation(chain[i], &child); err != nil {
			return err
		}
		trustee, found := s.resources.GetUser(chain[i].TrusteeUserID)
		if !found || !trustee.Enabled {
			return RefusedError{Message: forbiddenMessage}
		}
		trusteeDomain, found := s.resources.GetDomain(trustee.DomainID)
		if !found || !trusteeDomain.Enabled {
			return RefusedError{Message: forbiddenMessage}
		}
	}
	return nil
}

func (s *Service) trustPedigree(trust domain.TrustRecord) []domain.TrustRecord {
	chain := []domain.TrustRecord{trust}
	for current := trust; current.RedelegatedTrustID != ""; {
		parent, found := s.resources.GetTrust(current.RedelegatedTrustID)
		if !found {
			break
		}
		chain = append(chain, parent)
		current = parent
	}
	return chain
}

func (s *Service) trustView(trust domain.TrustRecord) Trust {
	view := Trust{TrustRecord: trust, Roles: []domain.RoleRecord{}}
	for _, roleID := range trust.RoleIDs {
		if role, found := s.resources.GetRole(roleID); found {
			view.Roles = append(view.Roles, role)
		}
	}
	return view
}

func (s *Service) purgeTrusts(match func(domain.TrustRecord) bool) {
	for _, trust := range s.resources.ListTrusts() {
		if match(trust) {
			s.resources.DeleteTrust(trust.ID)
		}
	}
}

func TrustTarget(trust domain.TrustRecord) map[string]any {
	target := attributes(trust.Extra)
	target["id"] = trust.ID
	target["trustor_user_id"] = trust.TrustorUserID
	target["trustee_user_id"] = trust.TrusteeUserID
	target["project_id"] = nilIfEmpty(trust.ProjectID)
	target["impersonation"] = trust.Impersonation
	target["expires_at"] = nil
	if trust.ExpiresAt != nil {
		target["expires_at"] = trust.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000000Z")
	}
	target["remaining_uses"] = nil
	if trust.RemainingUses != nil {
		target["remaining_uses"] = *trust.RemainingUses
	}
	target["deleted_at"] = nil
	target["redelegated_trust_id"] = nilIfEmpty(trust.RedelegatedTrustID)
	target["redelegation_count"] = trust.RedelegationCount
	if trust.RedelegationNull {
		target["redelegation_count"] = nil
	}
	roles := make([]any, 0, len(trust.RoleIDs))
	for _, roleID := range trust.RoleIDs {
		roles = append(roles, map[string]any{"id": roleID})
	}
	target["roles"] = roles
	return target
}
