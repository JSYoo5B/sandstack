package identity

import (
	"slices"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type Resources struct {
	mu                  sync.Mutex
	projects            []domain.ProjectRecord
	users               []domain.UserRecord
	groups              []domain.GroupRecord
	memberships         []domain.Membership
	expiringMemberships []domain.ExpiringMembership
	roles               []domain.RoleRecord
	implications        []domain.ImpliedRole
	assignments         []domain.Assignment
	catalog             catalog
	trusts              []domain.TrustRecord
	registeredLimits    []domain.RegisteredLimit
	limits              []domain.Limit
	domainConfigs       map[string]domain.DomainConfig
	consumers           []domain.Consumer
	oauth1Requests      []domain.OAuth1RequestToken
	oauth1Access        []domain.OAuth1AccessToken
	mappings            []domain.Mapping
	identityProviders   []domain.IdentityProvider
	federationProtocols []domain.FederationProtocol
	serviceProviders    []domain.ServiceProvider
	userFederated       []domain.UserFederatedAssociation
	authReceipts        map[string]domain.AuthReceiptRecord
	revocations         []domain.RevocationEvent
}

func NewResources() *Resources {
	return &Resources{catalog: newCatalog()}
}

func (r *Resources) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.projects = nil
	r.users = nil
	r.groups = nil
	r.memberships = nil
	r.roles = nil
	r.implications = nil
	r.assignments = nil
	r.catalog = newCatalog()
	r.trusts = nil
	r.registeredLimits = nil
	r.limits = nil
	r.domainConfigs = nil
	r.consumers = nil
	r.oauth1Requests = nil
	r.oauth1Access = nil
	r.mappings = nil
	r.identityProviders = nil
	r.federationProtocols = nil
	r.serviceProviders = nil
	r.userFederated = nil
	r.expiringMemberships = nil
	r.authReceipts = nil
	r.revocations = nil
}

func (r *Resources) AssignmentGraph() domain.AssignmentGraph {
	r.mu.Lock()
	defer r.mu.Unlock()

	graph := domain.AssignmentGraph{
		Projects:     make([]domain.ProjectNode, 0, len(r.projects)),
		Roles:        make([]domain.RoleNode, 0, len(r.roles)),
		Implications: slices.Clone(r.implications),
		Memberships:  slices.Clone(r.memberships),
		Assignments:  slices.Clone(r.assignments),
	}
	for _, project := range r.projects {
		graph.Projects = append(graph.Projects, project.Node())
	}
	for _, role := range r.roles {
		graph.Roles = append(graph.Roles, role.Node())
	}
	return graph
}

func cloneAll[T any](records []T, clone func(T) T) []T {
	clones := make([]T, 0, len(records))
	for _, record := range records {
		clones = append(clones, clone(record))
	}
	return clones
}

func find[T any](records []T, match func(T) bool) (int, bool) {
	i := slices.IndexFunc(records, match)
	return i, i >= 0
}
