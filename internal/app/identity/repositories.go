package identity

import (
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type DomainRepository interface {
	CreateDomain(record domain.DomainRecord) bool
	GetDomain(id string) (domain.DomainRecord, bool)
	FindDomain(name string) (domain.DomainRecord, bool)
	ListDomains() []domain.DomainRecord
	UpdateDomain(record domain.DomainRecord) bool
	DeleteDomain(id string) bool
}

type ProjectRepository interface {
	CreateProject(record domain.ProjectRecord) bool
	GetProject(id string) (domain.ProjectRecord, bool)
	FindProject(domainID, name string) (domain.ProjectRecord, bool)
	ListProjects() []domain.ProjectRecord
	ListProjectParents(id string) []domain.ProjectRecord
	ListProjectSubtree(id string) []domain.ProjectRecord
	UpdateProject(record domain.ProjectRecord) bool
	DeleteProject(id string) bool
}

type UserRepository interface {
	CreateUser(record domain.UserRecord) bool
	GetUser(id string) (domain.UserRecord, bool)
	FindUser(domainID, name string) (domain.UserRecord, bool)
	ListUsers() []domain.UserRecord
	UpdateUser(record domain.UserRecord) bool
	DeleteUser(id string) bool
}

type GroupRepository interface {
	CreateGroup(record domain.GroupRecord) bool
	GetGroup(id string) (domain.GroupRecord, bool)
	FindGroup(domainID, name string) (domain.GroupRecord, bool)
	ListGroups() []domain.GroupRecord
	UpdateGroup(record domain.GroupRecord) bool
	DeleteGroup(id string) bool

	AddGroupMember(groupID, userID string) bool
	RemoveGroupMember(groupID, userID string) bool
	IsGroupMember(groupID, userID string) bool
	ListGroupMembers(groupID string) []domain.UserRecord
	ListUserGroups(userID string) []domain.GroupRecord
	VerifyExpiringMembership(record domain.ExpiringMembership) bool
	RemoveStaleExpiringMemberships(userID, idpID string, keepGroupIDs []string) bool
	ListExpiringMemberships(userID string) []domain.ExpiringMembership
	ListExpiringMembershipUserIDs() []string
}

type RoleRepository interface {
	CreateRole(record domain.RoleRecord) bool
	GetRole(id string) (domain.RoleRecord, bool)
	FindRole(domainID, name string) (domain.RoleRecord, bool)
	ListRoles() []domain.RoleRecord
	UpdateRole(record domain.RoleRecord) bool
	DeleteRole(id string) bool

	CreateImpliedRole(implication domain.ImpliedRole) bool
	HasImpliedRole(implication domain.ImpliedRole) bool
	DeleteImpliedRole(implication domain.ImpliedRole) bool
	ListImpliedRoles(priorRoleID string) []domain.ImpliedRole
	ListRoleInferences() []domain.ImpliedRole
}

type AssignmentRepository interface {
	AddAssignment(assignment domain.Assignment) bool
	HasAssignment(assignment domain.Assignment) bool
	RemoveAssignment(assignment domain.Assignment) bool
	AssignmentGraph() domain.AssignmentGraph
	// UserAssignmentGraph holds only what decides the roles of one user on one
	// project or domain, or on the system when targetID is empty.
	UserAssignmentGraph(userID, targetID string) domain.AssignmentGraph
}

type ResourceRepository interface {
	DomainRepository
	ProjectRepository
	UserRepository
	GroupRepository
	RoleRepository
	AssignmentRepository
	CatalogRepository
	EndpointFilterRepository
	PolicyRepository
	TrustRepository
	RegisteredLimitRepository
	LimitRepository
	DomainConfigRepository
	ConsumerRepository
	OAuth1Repository
	MappingRepository
	IdentityProviderRepository
	FederationProtocolRepository
	ServiceProviderRepository
	UserFederatedRepository
	AuthReceiptRepository
	RevocationEventRepository
	Clear()
}

type LimitRepository interface {
	CreateLimits(records []domain.Limit) bool
	GetLimit(id string) (domain.Limit, bool)
	ListLimits() []domain.Limit
	UpdateLimit(record domain.Limit) bool
	DeleteLimit(id string) bool
}

type RegisteredLimitRepository interface {
	CreateRegisteredLimits(records []domain.RegisteredLimit) bool
	GetRegisteredLimit(id string) (domain.RegisteredLimit, bool)
	ListRegisteredLimits() []domain.RegisteredLimit
	UpdateRegisteredLimit(record domain.RegisteredLimit) bool
	DeleteRegisteredLimit(id string) bool
}

// DomainConfigRepository keeps sensitive options alongside readable stored data;
// application policy and projection decide what may be returned to clients.
type DomainConfigRepository interface {
	GetDomainConfig(domainID string) domain.DomainConfig
	SetDomainConfig(domainID string, config domain.DomainConfig)
}

type ConsumerRepository interface {
	CreateConsumer(record domain.Consumer) bool
	GetConsumer(id string) (domain.Consumer, bool)
	ListConsumers() []domain.Consumer
	UpdateConsumer(record domain.Consumer) bool
	DeleteConsumer(id string) bool
}

type OAuth1Repository interface {
	CreateOAuth1RequestToken(record domain.OAuth1RequestToken) bool
	GetOAuth1RequestToken(id string) (domain.OAuth1RequestToken, bool)
	UpdateOAuth1RequestToken(record domain.OAuth1RequestToken) bool
	ExchangeOAuth1RequestToken(requestID string, access domain.OAuth1AccessToken) (domain.OAuth1AccessToken, bool)
	GetOAuth1AccessToken(id string) (domain.OAuth1AccessToken, bool)
	ListOAuth1AccessTokens(userID string) []domain.OAuth1AccessToken
	DeleteOAuth1AccessToken(id string) bool
}

type MappingRepository interface {
	CreateMapping(record domain.Mapping) bool
	GetMapping(id string) (domain.Mapping, bool)
	ListMappings() []domain.Mapping
	UpdateMapping(record domain.Mapping) bool
	DeleteMapping(id string) bool
}

type IdentityProviderRepository interface {
	CreateIdentityProvider(record domain.IdentityProvider) bool
	GetIdentityProvider(id string) (domain.IdentityProvider, bool)
	ListIdentityProviders() []domain.IdentityProvider
	UpdateIdentityProvider(record domain.IdentityProvider) bool
	DeleteIdentityProvider(id string) bool
}

type FederationProtocolRepository interface {
	CreateProtocol(record domain.FederationProtocol) bool
	GetProtocol(idpID, id string) (domain.FederationProtocol, bool)
	ListProtocols(idpID string) []domain.FederationProtocol
	UpdateProtocol(record domain.FederationProtocol) bool
	DeleteProtocol(idpID, id string) bool
}

type ServiceProviderRepository interface {
	CreateServiceProvider(record domain.ServiceProvider) bool
	GetServiceProvider(id string) (domain.ServiceProvider, bool)
	ListServiceProviders() []domain.ServiceProvider
	UpdateServiceProvider(record domain.ServiceProvider) bool
	DeleteServiceProvider(id string) bool
}

type UserFederatedRepository interface {
	CreateUserFederatedAssociation(record domain.UserFederatedAssociation) bool
	ListUserFederatedAssociations(userID string) []domain.UserFederatedAssociation
	ListFederatedAssociations() []domain.UserFederatedAssociation
	DeleteUserFederatedAssociations(userID string)
	UpdateUserWithFederatedName(record domain.UserRecord) bool
	UpdateFederatedDisplayName(idpID, protocolID, uniqueID, displayName string)
}

type AuthReceiptRepository interface {
	CreateAuthReceipt(record domain.AuthReceiptRecord) bool
	GetAuthReceipt(id string) (domain.AuthReceiptRecord, bool)
}

type RevocationEventRepository interface {
	AddRevocationEvent(event domain.RevocationEvent, pruneBefore time.Time)
	ListRevocationEvents(since *time.Time) []domain.RevocationEvent
	RevocationEventsFrom(issued time.Time) []domain.RevocationEvent
}
