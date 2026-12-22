package identity

import (
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ProhibitedImpliedRoles = []string{"admin"}

const nullDomainID = "<<null>>"

type RoleQueryFilter struct {
	Attribute     string
	Comparator    string
	Value         string
	CaseSensitive bool
}

type RoleListRequest struct {
	DomainScoped bool
	Filters      []RoleQueryFilter
	PolicyValues map[string]string
	Limit        string
}

type RoleInference struct {
	Prior   domain.RoleRecord
	Implies []domain.RoleRecord
}

func (s *Service) ListRoles(token string, request RoleListRequest) ([]domain.RoleRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	action := "identity:list_roles"
	if request.DomainScoped {
		action = "identity:list_domain_roles"
	}
	if err := s.enforce(current, PolicyRequest{Action: action, Filters: request.PolicyValues}); err != nil {
		return nil, ListPage{}, err
	}
	filters := slices.Clone(request.Filters)
	if !request.DomainScoped {
		filters = append(filters, RoleQueryFilter{Attribute: "domain_id", Comparator: "global"})
	}
	roles := s.resources.ListRoles()
	var deferred []RoleQueryFilter
	for _, filter := range filters {
		if filter.storeSatisfied() {
			roles = slices.DeleteFunc(roles, func(role domain.RoleRecord) bool { return !filter.storeMatch(role) })
		} else {
			deferred = append(deferred, filter)
		}
	}
	for _, filter := range deferred {
		kept := roles[:0]
		for _, role := range roles {
			match, err := filter.recordMatch(role)
			if err != nil {
				return nil, ListPage{}, err
			}
			if match {
				kept = append(kept, role)
			}
		}
		roles = kept
	}
	if roles == nil {
		roles = []domain.RoleRecord{}
	}
	return limitPage(roles, request.Limit)
}

func (f RoleQueryFilter) storeSatisfied() bool {
	switch f.Comparator {
	case "equals", "global":
		return true
	case "contains", "startswith", "endswith":
		return !f.CaseSensitive
	}
	return false
}

func (f RoleQueryFilter) storeMatch(role domain.RoleRecord) bool {
	stored := role.Name
	if f.Attribute == "domain_id" {
		stored = role.DomainID
		if role.Global() {
			stored = nullDomainID
		}
	}
	switch f.Comparator {
	case "global":
		return role.Global()
	case "equals":
		return stored == f.Value
	}
	return compare(f.Comparator, strings.ToLower(stored), strings.ToLower(f.Value))
}

func (f RoleQueryFilter) recordMatch(role domain.RoleRecord) (bool, error) {
	value, present := role.Name, true
	if f.Attribute == "domain_id" {
		value, present = role.DomainID, !role.Global()
	}
	if !f.CaseSensitive {
		if !present {
			return false, ErrUnexpected
		}
		return true, nil
	}
	switch f.Comparator {
	case "contains", "startswith", "endswith":
		if !present {
			return false, ErrUnexpected
		}
		return compare(f.Comparator, value, f.Value), nil
	}
	return true, nil
}

func compare(comparator, value, filter string) bool {
	switch comparator {
	case "contains":
		return strings.Contains(value, filter)
	case "startswith":
		return strings.HasPrefix(value, filter)
	case "endswith":
		return strings.HasSuffix(value, filter)
	}
	return true
}

func (s *Service) GetRole(token, roleID string) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.authorizeRole(token, roleID, "get", nil)
}

func (s *Service) authorizeRole(token, roleID, verb string, body map[string]any) (domain.RoleRecord, error) {
	current, err := s.session(token)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	role, found := s.resources.GetRole(roleID)
	if !found {
		return domain.RoleRecord{}, NotFoundError{Kind: "role", ID: roleID}
	}
	action := "identity:" + verb + "_role"
	if !role.Global() {
		action = "identity:" + verb + "_domain_role"
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"role_id": roleID},
		Target:     map[string]any{"role": RoleTarget(role)},
		Body:       body,
	}); err != nil {
		return domain.RoleRecord{}, err
	}
	return role, nil
}

func (s *Service) CreateRole(token string, request map[string]any) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	body, given := request["role"].(map[string]any)
	if !given {
		body = map[string]any{}
	}
	policyRequest := PolicyRequest{Action: "identity:create_role", Body: request}
	if domainID, _ := body["domain_id"].(string); domainID != "" {
		policyRequest = PolicyRequest{
			Action: "identity:create_domain_role", Target: map[string]any{"role": body}, Body: request,
		}
	}
	if err := s.enforce(current, policyRequest); err != nil {
		return domain.RoleRecord{}, err
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.RoleRecord{}, err
	}

	normalized := map[string]any{}
	for key, value := range body {
		normalized[strings.NewReplacer(":", "_", "-", "_").Replace(key)] = value
	}
	role := domain.RoleRecord{ID: id, Options: domain.Attributes{}, Extra: domain.Attributes{}}
	explicitDomain := false
	for key, value := range normalized {
		switch key {
		case "id", "extra":
		case "name":
			role.Name, _ = value.(string)
		case "domain_id":
			role.DomainID, _ = value.(string)
			explicitDomain = value != nil
		case "description":
			if text, ok := value.(string); ok {
				role.Description = &text
			}
		case "options":
			applyRoleOptions(role.Options, value)
		default:
			role.Extra[key] = value
		}
	}
	if role.Name == "" {
		return domain.RoleRecord{}, ErrUnexpected
	}
	if !s.resources.CreateRole(role) {
		return domain.RoleRecord{}, roleConflict(role.Name, explicitDomain, role.DomainID)
	}
	created, _ := s.resources.GetRole(id)
	return created, nil
}

func (s *Service) UpdateRole(token, roleID string, request map[string]any) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	original, err := s.authorizeRole(token, roleID, "update", request)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	patch, _ := request["role"].(map[string]any)
	if id, given := patch["id"]; given && id != nil && id != roleID {
		return domain.RoleRecord{}, ValidationError{Message: "Cannot change ID"}
	}
	if original.Immutable() {
		options, _ := patch["options"].(map[string]any)
		immutable, set := options[domain.ImmutableOption]
		if len(patch) > 1 || !set || (immutable != nil && immutable != false) {
			return domain.RoleRecord{}, RefusedError{Message: "Unable to update immutable role resource: `" +
				roleID + ". Set resource option \"immutable\" to false first."}
		}
	}
	domainValue, domainGiven := patch["domain_id"]
	if domainGiven && domainValue != nilIfEmpty(original.DomainID) {
		return domain.RoleRecord{}, ValidationError{Message: "Update of `domain_id` is not allowed."}
	}

	updated := original.Clone()
	if updated.Options == nil {
		updated.Options = domain.Attributes{}
	}
	if updated.Extra == nil {
		updated.Extra = domain.Attributes{}
	}
	for key, value := range patch {
		switch key {
		case "id", "extra", "domain_id":
		case "name":
			updated.Name, _ = value.(string)
		case "description":
			updated.Description = nil
			if text, ok := value.(string); ok {
				updated.Description = &text
			}
		case "options":
			applyRoleOptions(updated.Options, value)
		default:
			updated.Extra[key] = value
		}
	}
	if !s.resources.UpdateRole(updated) {
		name, _ := patch["name"].(string)
		return domain.RoleRecord{}, roleConflict(name, domainGiven && domainValue != nil, original.DomainID)
	}
	stored, _ := s.resources.GetRole(roleID)
	return stored, nil
}

func (s *Service) DeleteRole(token, roleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	role, err := s.authorizeRole(token, roleID, "delete", nil)
	if err != nil {
		return err
	}
	if role.Immutable() {
		return RefusedError{Message: "Unable to delete immutable role resource: `" + roleID +
			". Set resource option \"immutable\" to false first."}
	}
	for _, assignment := range s.assignmentGraph().Assignments {
		if assignment.RoleID != roleID || assignment.ActorKind != domain.ActorUser ||
			assignment.TargetKind != domain.TargetProject {
			continue
		}
		for _, credential := range s.credentials.List(assignment.ActorID, "") {
			if credential.ProjectID == assignment.TargetID {
				s.credentials.Remove(credential.ID)
			}
		}
	}
	if !s.resources.DeleteRole(roleID) {
		return NotFoundError{Kind: "role", ID: roleID}
	}
	return nil
}

func applyRoleOptions(options domain.Attributes, value any) {
	given, _ := value.(map[string]any)
	for key, option := range given {
		if key != domain.ImmutableOption {
			continue
		}
		if option == nil {
			delete(options, key)
			continue
		}
		options[key] = option
	}
}

func roleConflict(name string, withDomain bool, domainID string) error {
	details := "Duplicate entry"
	switch {
	case name != "" && withDomain:
		details = fmt.Sprintf("Duplicate entry found with name %s at domain ID %s", name, domainID)
	case name != "":
		details = "Duplicate entry found with name " + name
	}
	return ConflictError{Kind: "role", Details: details}
}

func (s *Service) implicationTarget(
	token string, action string, priorRoleID, impliedRoleID string, withImplied bool,
) (domain.RoleRecord, domain.RoleRecord, error) {
	current, err := s.session(token)
	if err != nil {
		return domain.RoleRecord{}, domain.RoleRecord{}, err
	}
	prior, found := s.resources.GetRole(priorRoleID)
	if !found {
		return domain.RoleRecord{}, domain.RoleRecord{}, NotFoundError{Kind: "role", ID: priorRoleID}
	}
	target := map[string]any{"prior_role": RoleTarget(prior)}
	params := map[string]string{"prior_role_id": priorRoleID}
	var implied domain.RoleRecord
	if withImplied {
		implied, found = s.resources.GetRole(impliedRoleID)
		if !found {
			return domain.RoleRecord{}, domain.RoleRecord{}, NotFoundError{Kind: "role", ID: impliedRoleID}
		}
		target["implied_role"] = RoleTarget(implied)
		params["implied_role_id"] = impliedRoleID
	}
	if err := s.enforce(current, PolicyRequest{Action: action, PathParams: params, Target: target}); err != nil {
		return domain.RoleRecord{}, domain.RoleRecord{}, err
	}
	return prior, implied, nil
}

func (s *Service) ListImpliedRoles(token, priorRoleID string) (RoleInference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prior, _, err := s.implicationTarget(token, "identity:list_implied_roles", priorRoleID, "", false)
	if err != nil {
		return RoleInference{}, err
	}
	inference := RoleInference{Prior: prior, Implies: []domain.RoleRecord{}}
	for _, implication := range s.resources.ListImpliedRoles(priorRoleID) {
		if implied, found := s.resources.GetRole(implication.ImpliedRoleID); found {
			inference.Implies = append(inference.Implies, implied)
		}
	}
	return inference, nil
}

func (s *Service) GetImpliedRole(token, priorRoleID, impliedRoleID string) (RoleInference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.readImpliedRole(token, []string{"identity:get_implied_role"}, priorRoleID, impliedRoleID)
}

func (s *Service) CheckImpliedRole(token, priorRoleID, impliedRoleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.readImpliedRole(token,
		[]string{"identity:check_implied_role", "identity:get_implied_role"}, priorRoleID, impliedRoleID)
	return err
}

func (s *Service) readImpliedRole(
	token string, actions []string, priorRoleID, impliedRoleID string,
) (RoleInference, error) {
	var prior, implied domain.RoleRecord
	for _, action := range actions {
		var err error
		prior, implied, err = s.implicationTarget(token, action, priorRoleID, impliedRoleID, true)
		if err != nil {
			return RoleInference{}, err
		}
	}
	implication := domain.ImpliedRole{PriorRoleID: priorRoleID, ImpliedRoleID: impliedRoleID}
	if !s.resources.HasImpliedRole(implication) {
		return RoleInference{}, ImpliedRoleNotFoundError{Implication: implication}
	}
	return RoleInference{Prior: prior, Implies: []domain.RoleRecord{implied}}, nil
}

func (s *Service) CreateImpliedRole(token, priorRoleID, impliedRoleID string) (RoleInference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prior, implied, err := s.implicationTarget(
		token, "identity:create_implied_role", priorRoleID, impliedRoleID, true)
	if err != nil {
		return RoleInference{}, err
	}
	if slices.Contains(ProhibitedImpliedRoles, implied.Name) || (prior.Global() && !implied.Global()) {
		return RoleInference{}, RefusedError{Message: impliedRoleID + " cannot be an implied roles."}
	}
	if !s.resources.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: priorRoleID, ImpliedRoleID: impliedRoleID}) {
		return RoleInference{}, ConflictError{Kind: "implied_role", Details: "Duplicate entry"}
	}
	return RoleInference{Prior: prior, Implies: []domain.RoleRecord{implied}}, nil
}

func (s *Service) DeleteImpliedRole(token, priorRoleID, impliedRoleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, _, err := s.implicationTarget(
		token, "identity:delete_implied_role", priorRoleID, impliedRoleID, true); err != nil {
		return err
	}
	implication := domain.ImpliedRole{PriorRoleID: priorRoleID, ImpliedRoleID: impliedRoleID}
	if !s.resources.DeleteImpliedRole(implication) {
		return ImpliedRoleNotFoundError{Implication: implication}
	}
	return nil
}

func (s *Service) ListRoleInferences(token string) ([]RoleInference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:list_role_inference_rules"}); err != nil {
		return nil, err
	}
	inferences := []RoleInference{}
	for _, implication := range s.resources.ListRoleInferences() {
		prior, priorFound := s.resources.GetRole(implication.PriorRoleID)
		implied, impliedFound := s.resources.GetRole(implication.ImpliedRoleID)
		if !priorFound || !impliedFound {
			return nil, ErrUnexpected
		}
		i := slices.IndexFunc(inferences, func(inference RoleInference) bool { return inference.Prior.ID == prior.ID })
		if i < 0 {
			inferences = append(inferences, RoleInference{Prior: prior})
			i = len(inferences) - 1
		}
		inferences[i].Implies = append(inferences[i].Implies, implied)
	}
	return inferences, nil
}

type ImpliedRoleNotFoundError struct {
	Implication domain.ImpliedRole
}

func (e ImpliedRoleNotFoundError) Error() string {
	return e.Implication.PriorRoleID + " does not imply " + e.Implication.ImpliedRoleID + "."
}

func (e ImpliedRoleNotFoundError) Is(target error) bool {
	return target == ErrNotFound
}
