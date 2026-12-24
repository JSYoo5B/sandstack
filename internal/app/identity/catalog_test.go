package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const (
	catalogIdentityServiceID  = "identity-service"
	catalogIdentityEndpointID = "identity-endpoint"
	catalogComputeServiceID   = "compute-service"
	catalogComputeEndpointID  = "compute-endpoint"
)

type CatalogSuite struct {
	suite.Suite
	service *app.Service
	fixture domain.Fixture
	admin   string
	member  string
}

func TestCatalogSuite(t *testing.T) {
	suite.Run(t, new(CatalogSuite))
}

func (s *CatalogSuite) SetupTest() {
	fixture, credentials := testIdentity()
	service, err := app.New(app.Bootstrap{
		Fixture: fixture, FixturePassword: credentials.Password,
		Catalog: []domain.CatalogEntry{{
			ServiceID: catalogIdentityServiceID, EndpointID: catalogIdentityEndpointID,
			Type: "identity", Name: "keystone", Path: "/identity/v3",
		}, {
			ServiceID: catalogComputeServiceID, EndpointID: catalogComputeEndpointID,
			Type: "compute", Name: "nova", Path: "/compute/v2.1", ProjectScoped: true,
		}},
	}, time.Hour, time.Now, func() string { return "entropy" }, store.NewResources(), store.New(),
		store.NewApplicationCredentials(), nil)
	s.Require().NoError(err)
	s.service = service.WithResourceIDs(idSequence(generatedIDs(64)...))
	s.fixture = fixture
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
	member, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	s.member = member.ID
}

func (s *CatalogSuite) createService(body map[string]any) domain.Service {
	s.T().Helper()
	created, err := s.service.CreateService(s.admin, body)
	s.Require().NoError(err)
	return created
}

func (s *CatalogSuite) createEndpoint(body map[string]any) domain.Endpoint {
	s.T().Helper()
	created, err := s.service.CreateEndpoint(s.admin, body)
	s.Require().NoError(err)
	return created
}

func catalogEntry(catalog []domain.CatalogService, serviceType string) (domain.CatalogService, bool) {
	for _, entry := range catalog {
		if entry.Type == serviceType {
			return entry, true
		}
	}
	return domain.CatalogService{}, false
}

func (s *CatalogSuite) TestBootstrapCatalogSubstitutesTheTokenProject() {
	projectCatalog := s.service.Catalog(s.fixture.User.ID, s.fixture.Project.ID)
	systemCatalog := s.service.Catalog(app.AdminUserID, "")

	s.Require().Len(projectCatalog, 2)
	compute, _ := catalogEntry(projectCatalog, "compute")
	s.Equal("nova", compute.Name)
	s.Require().Len(compute.Endpoints, 1)
	regionID := app.BootstrapRegionID
	s.Equal(domain.Endpoint{
		ID: catalogComputeEndpointID, Interface: "public", RegionID: &regionID,
		ServiceID: catalogComputeServiceID, URL: "/compute/v2.1/" + s.fixture.Project.ID, Enabled: true,
		Extra: domain.Attributes{}, HostRelative: true,
	}, compute.Endpoints[0])
	systemCompute, _ := catalogEntry(systemCatalog, "compute")
	s.Empty(systemCompute.Endpoints)
	systemIdentity, _ := catalogEntry(systemCatalog, "identity")
	s.Require().Len(systemIdentity.Endpoints, 1)
	s.Equal("/identity/v3", systemIdentity.Endpoints[0].URL)
}

func (s *CatalogSuite) TestTokenCatalogRequiresAProjectScope() {
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)

	_, systemErr := s.service.TokenCatalog(system.ID)
	catalog, memberErr := s.service.TokenCatalog(s.member)

	s.ErrorIs(systemErr, app.ErrProjectScopeRequired)
	s.Require().NoError(memberErr)
	s.Len(catalog, 2)
}

func (s *CatalogSuite) TestRegionsCreateWithGeneratedOrChosenIDs() {
	generated, generatedErr := s.service.CreateRegion(s.admin, map[string]any{"description": nil, "x-extra": 1})
	chosen, chosenErr := s.service.PutRegion(s.admin, "child", map[string]any{"parent_region_id": generated.ID})
	_, conflictErr := s.service.PutRegion(s.admin, "child", map[string]any{"id": "other"})
	_, duplicateErr := s.service.CreateRegion(s.admin, map[string]any{"id": "child"})
	_, parentErr := s.service.CreateRegion(s.admin, map[string]any{"parent_region_id": "missing"})
	listed, listErr := s.service.ListRegions(s.member,
		app.NewListFilters(map[string][]string{"parent_region_id": {generated.ID}}, app.RegionListFilters...))

	s.Require().NoError(generatedErr)
	s.Equal(domain.Region{ID: "generated-aa", Extra: domain.Attributes{"x_extra": 1}}, generated)
	s.Require().NoError(chosenErr)
	s.Equal(generated.ID, chosen.ParentRegionID)
	s.EqualError(conflictErr, `Conflicting region IDs specified: "child" != "other"`)
	s.EqualError(duplicateErr, "Conflict occurred attempting to store region - Duplicate ID, child..")
	s.EqualError(parentErr, "Could not find region: missing.")
	s.Require().NoError(listErr)
	s.Equal([]string{"child"}, regionIDs(listed))
}

func (s *CatalogSuite) TestRegionUpdatesRefuseCyclesAndForeignIDs() {
	_, err := s.service.PutRegion(s.admin, "parent", map[string]any{})
	s.Require().NoError(err)
	_, err = s.service.PutRegion(s.admin, "child", map[string]any{"parent_region_id": "parent"})
	s.Require().NoError(err)

	_, cycleErr := s.service.UpdateRegion(s.admin, "parent", map[string]any{"parent_region_id": "child"})
	_, idErr := s.service.UpdateRegion(s.admin, "parent", map[string]any{"id": "other"})
	_, parentErr := s.service.UpdateRegion(s.admin, "absent", map[string]any{"parent_region_id": "missing"})
	updated, updateErr := s.service.UpdateRegion(s.admin, "child", map[string]any{
		"parent_region_id": nil, "description": "loose",
	})

	s.EqualError(cycleErr, "The specified parent region parent would create a circular region hierarchy.")
	s.EqualError(idErr, "Cannot change ID")
	s.EqualError(parentErr, "Could not find region: missing.")
	s.Require().NoError(updateErr)
	s.Equal(domain.Region{ID: "child", Description: "loose", Extra: domain.Attributes{}}, updated)
}

func (s *CatalogSuite) TestRegionDeletionCascadesToChildrenWithoutEndpoints() {
	_, err := s.service.PutRegion(s.admin, "child", map[string]any{"parent_region_id": app.BootstrapRegionID})
	s.Require().NoError(err)
	_, err = s.service.PutRegion(s.admin, "leaf", map[string]any{"parent_region_id": "child"})
	s.Require().NoError(err)
	_, err = s.service.PutRegion(s.admin, "grandchild", map[string]any{"parent_region_id": "leaf"})
	s.Require().NoError(err)

	inUseErr := s.service.DeleteRegion(s.admin, app.BootstrapRegionID)
	memberErr := s.service.DeleteRegion(s.member, "child")
	deleteErr := s.service.DeleteRegion(s.admin, "child")
	missingErr := s.service.DeleteRegion(s.admin, "child")
	remaining, listErr := s.service.ListRegions(s.admin, app.ListFilters{})

	s.EqualError(inUseErr, "Unable to delete region RegionOne because it or its child regions have associated endpoints.")
	s.ErrorIs(inUseErr, app.ErrForbidden)
	s.EqualError(memberErr, "You are not authorized to perform the requested action: identity:delete_region.")
	s.NoError(deleteErr)
	s.EqualError(missingErr, "Could not find region: child.")
	s.Require().NoError(listErr)
	s.Equal([]string{app.BootstrapRegionID}, regionIDs(remaining))
}

func (s *CatalogSuite) TestServicesApplyKeystoneDefaultsAndFilters() {
	created := s.createService(map[string]any{"type": "object-store", "description": "swift", "x:attr": true})
	named := s.createService(map[string]any{"type": "object-store", "name": "swift", "enabled": false})

	byType, _, typeErr := s.service.ListServices(s.admin,
		app.NewListFilters(map[string][]string{"type": {"object-store"}}, app.ServiceListFilters...), "")
	byName, _, nameErr := s.service.ListServices(s.admin,
		app.NewListFilters(map[string][]string{"name__icontains": {"SWI"}}, app.ServiceListFilters...), "")
	_, _, memberErr := s.service.ListServices(s.member, app.ListFilters{}, "")
	updated, updateErr := s.service.UpdateService(s.admin, created.ID, map[string]any{"name": "renamed"})
	_, changeErr := s.service.UpdateService(s.admin, created.ID, map[string]any{"id": "other"})
	_, missingErr := s.service.GetService(s.admin, "missing")

	s.Equal(domain.Service{ID: created.ID, Type: "object-store", Enabled: true, Extra: domain.Attributes{
		"name": "", "description": "swift", "x_attr": true,
	}}, created)
	s.Require().NoError(typeErr)
	s.Equal([]string{created.ID, named.ID}, serviceIDs(byType))
	s.Require().NoError(nameErr)
	s.Equal([]string{named.ID}, serviceIDs(byName))
	s.EqualError(memberErr, "You are not authorized to perform the requested action: identity:list_services.")
	s.Require().NoError(updateErr)
	s.Equal("renamed", updated.Name())
	s.EqualError(changeErr, "Cannot change ID")
	s.EqualError(missingErr, "Could not find service: missing.")
}

func (s *CatalogSuite) TestEndpointsValidateReferencesAndCreateLegacyRegions() {
	service := s.createService(map[string]any{"type": "object-store", "name": "swift"})

	created, createErr := s.service.CreateEndpoint(s.admin, map[string]any{
		"interface": "internal", "service_id": service.ID, "url": "http://swift.example/$(project_id)s",
		"region": "RegionTwo", "name": "swift-internal",
	})
	_, urlErr := s.service.CreateEndpoint(s.admin, map[string]any{
		"interface": "public", "service_id": service.ID, "url": "http://swift.example/$(domain_id)s",
	})
	_, serviceErr := s.service.CreateEndpoint(s.admin, map[string]any{
		"interface": "public", "service_id": "missing", "url": "http://swift.example",
	})
	_, regionErr := s.service.CreateEndpoint(s.admin, map[string]any{
		"interface": "public", "service_id": service.ID, "url": "http://swift.example", "region_id": "missing",
	})
	_, updateRegionErr := s.service.UpdateEndpoint(s.admin, "missing", map[string]any{"region_id": "absent"})
	_, missingErr := s.service.UpdateEndpoint(s.admin, "missing", map[string]any{"url": "http://x"})
	region, regionLookupErr := s.service.GetRegion(s.admin, "RegionTwo")

	s.Require().NoError(createErr)
	regionID := "RegionTwo"
	s.Equal(domain.Endpoint{
		ID: created.ID, Interface: "internal", RegionID: &regionID, ServiceID: service.ID,
		URL: "http://swift.example/$(project_id)s", Enabled: true, Extra: domain.Attributes{"name": "swift-internal"},
	}, created)
	suffix := " The server could not comply with the request since it is either malformed or otherwise " +
		"incorrect. The client is assumed to be in error."
	s.EqualError(urlErr, "Cannot create an endpoint with an invalid URL: http://swift.example/$(domain_id)s.")
	s.EqualError(serviceErr, "Expecting to find endpoint service_id in service table."+suffix)
	s.EqualError(regionErr, "Expecting to find endpoint region_id in region table."+suffix)
	s.EqualError(updateRegionErr, "Expecting to find endpoint region_id in region table."+suffix)
	s.EqualError(missingErr, "Could not find endpoint: missing.")
	s.Require().NoError(regionLookupErr)
	s.Equal("RegionTwo", region.ID)
}

func (s *CatalogSuite) TestCatalogFollowsStoredServicesAndEndpoints() {
	service := s.createService(map[string]any{"type": "object-store", "name": "swift"})
	endpoint := s.createEndpoint(map[string]any{
		"interface": "public", "service_id": service.ID,
		"url": "http://swift.example/$(user_id)s/$(tenant_id)s", "description": "store",
	})
	disabled := s.createEndpoint(map[string]any{
		"interface": "admin", "service_id": service.ID, "url": "http://swift.example/admin", "enabled": false,
	})
	malformed := s.createEndpoint(map[string]any{
		"interface": "internal", "service_id": service.ID, "url": "http://swift.example/internal",
	})
	_, err := s.service.UpdateEndpoint(s.admin, malformed.ID, map[string]any{"url": "http://swift.example/$(bad)s"})
	s.Require().NoError(err)

	catalog := s.service.Catalog(s.fixture.User.ID, s.fixture.Project.ID)
	_, err = s.service.UpdateService(s.admin, service.ID, map[string]any{"enabled": false})
	s.Require().NoError(err)
	hidden := s.service.Catalog(s.fixture.User.ID, s.fixture.Project.ID)
	s.Require().NoError(s.service.DeleteService(s.admin, service.ID))
	_, endpointErr := s.service.GetEndpoint(s.admin, endpoint.ID)

	entry, found := catalogEntry(catalog, "object-store")
	s.Require().True(found)
	s.Equal("swift", entry.Name)
	s.Require().Len(entry.Endpoints, 1)
	s.Equal(endpoint.ID, entry.Endpoints[0].ID)
	s.Equal("http://swift.example/"+s.fixture.User.ID+"/"+s.fixture.Project.ID, entry.Endpoints[0].URL)
	s.Equal(domain.Attributes{"description": "store"}, entry.Endpoints[0].Extra)
	s.NotEqual(disabled.ID, entry.Endpoints[0].ID)
	_, found = catalogEntry(hidden, "object-store")
	s.False(found)
	s.EqualError(endpointErr, "Could not find endpoint: "+endpoint.ID+".")
}

func regionIDs(regions []domain.Region) []string {
	ids := []string{}
	for _, region := range regions {
		ids = append(ids, region.ID)
	}
	return ids
}

func serviceIDs(services []domain.Service) []string {
	ids := []string{}
	for _, service := range services {
		ids = append(ids, service.ID)
	}
	return ids
}
