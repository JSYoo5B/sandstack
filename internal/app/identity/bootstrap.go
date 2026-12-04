package identity

import (
	"errors"
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	DefaultDomainID   = "default"
	DefaultDomainName = "Default"
	AdminRoleID       = "5e2a9c7b3d1f4e8a0b6c4d2e9f7a1b3c"
	ManagerRoleID     = "1c3f4d6e8a0b4c2d9e7f5a3b1c0d2e4f"
	MemberRoleID      = "4fdb10632d69421daf2048a40930eccb"
	ReaderRoleID      = "8a8ab9a8e9d04a6a9f2c38e1b7d0c5f4"
	ServiceRoleID     = "9b1d3f5a7c9e4b2d8f6a0c4e2b8d6f0a"
	AdminProjectID    = "d0c1b2a39e8f4c7d8b6a5f4e3d2c1b0a"
	AdminProjectName  = "admin"
	AdminUserID       = "7f3c2a1b9d8e4f6a8b0c1d2e3f4a5b6c"
	AdminUsername     = "admin"
	BootstrapRegionID = "RegionOne"
)

const (
	defaultDomainDescription = "The default domain"
	adminProjectDescription  = "Bootstrap project for initializing the cloud."
)

var ErrBootstrap = errors.New("identity bootstrap failed")

type Bootstrap struct {
	AdminPassword   string
	Fixture         domain.Fixture
	FixturePassword string
	Catalog         []domain.CatalogEntry
}

type bootstrapRole struct {
	role    domain.Role
	implies string
}

var bootstrapRoles = []bootstrapRole{
	{role: domain.Role{ID: ReaderRoleID, Name: "reader"}},
	{role: domain.Role{ID: MemberRoleID, Name: "member"}, implies: ReaderRoleID},
	{role: domain.Role{ID: ManagerRoleID, Name: "manager"}, implies: MemberRoleID},
	{role: domain.Role{ID: AdminRoleID, Name: "admin"}, implies: ManagerRoleID},
	{role: domain.Role{ID: ServiceRoleID, Name: "service"}},
}

func BootstrapRoles() []domain.Role {
	roles := make([]domain.Role, 0, len(bootstrapRoles))
	for _, role := range bootstrapRoles {
		roles = append(roles, role.role)
	}
	return roles
}

func (s *Service) runBootstrap() error {
	now := s.now()
	steps := []func() bool{
		func() bool {
			description := defaultDomainDescription
			return s.resources.CreateDomain(domain.DomainRecord{
				ID: DefaultDomainID, Name: DefaultDomainName, Description: &description, Enabled: true,
			})
		},
		func() bool {
			description := adminProjectDescription
			return s.resources.CreateProject(domain.ProjectRecord{
				ID: AdminProjectID, Name: AdminProjectName, DomainID: DefaultDomainID,
				ParentID: DefaultDomainID, Description: &description, Enabled: true,
			})
		},
		func() bool {
			user := domain.UserRecord{
				ID: AdminUserID, Name: AdminUsername, DomainID: DefaultDomainID, Enabled: true, CreatedAt: now,
			}
			if s.bootstrap.AdminPassword != "" {
				user.Passwords = []domain.Password{newPassword(user.ID, s.bootstrap.AdminPassword, now, false)}
			}
			return s.resources.CreateUser(user)
		},
	}
	for _, role := range bootstrapRoles {
		steps = append(steps, func() bool {
			created := s.resources.CreateRole(domain.RoleRecord{
				ID: role.role.ID, Name: role.role.Name, Options: domain.Attributes{domain.ImmutableOption: true},
			})
			return created && (role.implies == "" || s.resources.CreateImpliedRole(domain.ImpliedRole{
				PriorRoleID: role.role.ID, ImpliedRoleID: role.implies,
			}))
		})
	}
	steps = append(steps,
		func() bool {
			return s.resources.AddAssignment(domain.Assignment{
				RoleID: AdminRoleID, ActorKind: domain.ActorUser, ActorID: AdminUserID,
				TargetKind: domain.TargetProject, TargetID: AdminProjectID,
			})
		},
		func() bool {
			return s.resources.AddAssignment(domain.Assignment{
				RoleID: AdminRoleID, ActorKind: domain.ActorUser, ActorID: AdminUserID,
				TargetKind: domain.TargetSystem, TargetID: domain.SystemAll,
			})
		},
	)
	for i, step := range steps {
		if !step() {
			return fmt.Errorf("%w: step %d", ErrBootstrap, i+1)
		}
	}
	s.regions = []domain.Region{{ID: BootstrapRegionID}}
	s.catalog = slices.Clone(s.bootstrap.Catalog)
	for i := range s.catalog {
		if s.catalog[i].RegionID == "" {
			s.catalog[i].RegionID = BootstrapRegionID
		}
	}
	return s.bootstrapFixture()
}

func (s *Service) bootstrapFixture() error {
	fixture := s.bootstrap.Fixture
	if fixture.User.ID == "" && fixture.Project.ID == "" {
		return nil
	}
	for _, namespace := range []domain.Domain{fixture.User.Domain, fixture.Project.Domain} {
		if _, found := s.resources.GetDomain(namespace.ID); found {
			continue
		}
		description := namespace.Description
		if !s.resources.CreateDomain(domain.DomainRecord{
			ID: namespace.ID, Name: namespace.Name, Description: &description, Enabled: true,
		}) {
			return fmt.Errorf("%w: fixture domain %s", ErrBootstrap, namespace.ID)
		}
	}
	role, found := s.resources.GetRole(fixture.Role.ID)
	if !found || role.Name != fixture.Role.Name {
		return fmt.Errorf("%w: fixture role %s", ErrBootstrap, fixture.Role.ID)
	}
	description := ""
	now := s.now()
	created := s.resources.CreateProject(domain.ProjectRecord{
		ID: fixture.Project.ID, Name: fixture.Project.Name, DomainID: fixture.Project.Domain.ID,
		ParentID: fixture.Project.Domain.ID, Description: &description, Enabled: true,
	}) && s.resources.CreateUser(domain.UserRecord{
		ID: fixture.User.ID, Name: fixture.User.Name, DomainID: fixture.User.Domain.ID, Enabled: true,
		CreatedAt: now,
		Passwords: []domain.Password{newPassword(fixture.User.ID, s.bootstrap.FixturePassword, now, false)},
	}) && s.resources.AddAssignment(domain.Assignment{
		RoleID: fixture.Role.ID, ActorKind: domain.ActorUser, ActorID: fixture.User.ID,
		TargetKind: domain.TargetProject, TargetID: fixture.Project.ID,
	})
	if !created {
		return fmt.Errorf("%w: fixture %s", ErrBootstrap, fixture.User.Name)
	}
	return nil
}

func (s *Service) IssueAdminToken(system bool) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope := domain.TokenRecord{ProjectID: AdminProjectID}
	if system {
		scope = domain.TokenRecord{System: true}
	}
	return s.issue(issuance{userID: AdminUserID, methods: []string{"password"}, scope: scope})
}

func (s *Service) Regions() []domain.Region {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.regions)
}
