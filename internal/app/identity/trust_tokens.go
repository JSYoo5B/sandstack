package identity

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const trustScopedProofAction = "Using trust-scoped token to create another token. " +
	"Create a new trust-scoped token instead"

func (s *Service) resolveTrust(current *session) error {
	record := current.record
	trust, found := s.resources.GetTrust(record.TrustID)
	if !found || trust.Expired(s.now()) {
		return SubjectTokenError{Message: "Could not find trust: " + record.TrustID + ".", TrustMissing: true}
	}
	if err := s.validatePedigree(trust); err != nil {
		return err
	}
	if record.UserID != trust.TrusteeUserID {
		return RefusedError{Message: forbiddenMessage}
	}
	trustor, found := s.resources.GetUser(trust.TrustorUserID)
	if !found {
		return SubjectTokenError{Message: "Could not find user: " + trust.TrustorUserID + "."}
	}
	trustorDomain, found := s.resources.GetDomain(trustor.DomainID)
	if !found || !trustorDomain.Enabled {
		return SubjectTokenError{Message: "Trustor domain is disabled.", TokenMissing: true}
	}
	if !current.userDomain.Enabled {
		return SubjectTokenError{Message: "Trustee domain is disabled.", TokenMissing: true}
	}
	if !trustor.Enabled {
		return RefusedError{Message: forbiddenMessage}
	}
	if trust.ProjectID == "" {
		return NotFoundError{Kind: "project", ID: "None"}
	}
	effective := s.impliedRoleIDs(trust.RoleIDs)
	held := s.trustorRoleIDs(trust.TrustorUserID, trust.ProjectID)
	pedigree := s.trustPedigree(trust)
	original := s.trustorRoleIDs(pedigree[len(pedigree)-1].TrustorUserID, trust.ProjectID)
	current.roles, current.trustRoles = []domain.Role{}, []domain.RoleRecord{}
	for _, roleID := range effective {
		if !slices.Contains(held, roleID) || !slices.Contains(original, roleID) {
			return RefusedError{Message: forbiddenMessage}
		}
		if role, found := s.resources.GetRole(roleID); found && role.Global() {
			current.roles = append(current.roles, role.Reference())
			current.trustRoles = append(current.trustRoles, role)
		}
	}
	trustProject, found := s.resources.GetProject(trust.ProjectID)
	if !found {
		return NotFoundError{Kind: "project", ID: trust.ProjectID}
	}
	current.trustProject = &trustProject
	current.trust, current.trustee = &trust, current.user
	if trust.Impersonation {
		current.user, current.userDomain = trustor, trustorDomain
	}
	return nil
}

func (s *Service) trustScope(trustID string) (domain.TrustRecord, error) {
	trust, err := s.usableTrust(trustID)
	if err != nil {
		var missing NotFoundError
		if errors.As(err, &missing) {
			return domain.TrustRecord{}, ErrInvalidCredentials
		}
		return domain.TrustRecord{}, err
	}
	if trust.ProjectID != "" {
		if _, found := s.lookupProject(domain.Selector{ID: trust.ProjectID}); !found {
			return domain.TrustRecord{}, ErrInvalidCredentials
		}
		project, _ := s.resources.GetProject(trust.ProjectID)
		if !project.Enabled {
			return domain.TrustRecord{}, ErrInvalidCredentials
		}
	}
	return trust, nil
}

func (s *Service) consumeTrust(trust domain.TrustRecord) {
	if trust.RemainingUses == nil {
		return
	}
	stored, found := s.resources.GetTrust(trust.ID)
	if !found || stored.RemainingUses == nil {
		return
	}
	remaining := *stored.RemainingUses - 1
	stored.RemainingUses = &remaining
	s.resources.UpdateTrust(stored)
}

func cloneRoleRecords(roles []domain.RoleRecord) []domain.RoleRecord {
	if roles == nil {
		return nil
	}
	clones := make([]domain.RoleRecord, len(roles))
	for i, role := range roles {
		clones[i] = role.Clone()
	}
	return clones
}
