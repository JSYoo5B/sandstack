package identity_test

import (
	"errors"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *CatalogSuite) TestProjectEndpointAssociationsFilterTheCatalog() {
	project := s.fixture.Project.ID

	s.Require().NoError(s.service.AddProjectEndpoint(s.admin, project, catalogComputeEndpointID))
	duplicate := s.service.AddProjectEndpoint(s.admin, project, catalogComputeEndpointID)
	missingEndpoint := s.service.AddProjectEndpoint(s.admin, project, "absent")
	forbidden := s.service.AddProjectEndpoint(s.member, project, "absent")
	filtered := s.service.Catalog(s.fixture.User.ID, project)
	checked := s.service.CheckProjectEndpoint(s.admin, project, catalogComputeEndpointID)
	unchecked := s.service.CheckProjectEndpoint(s.admin, project, catalogIdentityEndpointID)
	listed, listErr := s.service.ListProjectEndpoints(s.admin, project)
	projects, projectsErr := s.service.ListEndpointProjects(s.admin, catalogComputeEndpointID)
	s.Require().NoError(s.service.RemoveProjectEndpoint(s.admin, project, catalogComputeEndpointID))
	removedAgain := s.service.RemoveProjectEndpoint(s.admin, project, catalogComputeEndpointID)
	unfiltered := s.service.Catalog(s.fixture.User.ID, project)

	s.EqualError(duplicate, "Conflict occurred attempting to store project_endpoint - Duplicate entry.")
	s.EqualError(missingEndpoint, "Could not find endpoint: absent.")
	s.ErrorIs(forbidden, app.ErrForbidden)
	s.Require().Len(filtered, 1)
	s.Equal("compute", filtered[0].Type)
	s.NoError(checked)
	s.EqualError(unchecked, "Endpoint "+catalogIdentityEndpointID+" not found in project "+project)
	s.ErrorIs(unchecked, app.ErrNotFound)
	s.Require().NoError(listErr)
	s.Equal([]string{catalogComputeEndpointID}, endpointIDs(listed))
	s.Require().NoError(projectsErr)
	s.Require().Len(projects, 1)
	s.Equal(project, projects[0].ID)
	s.EqualError(removedAgain, "Endpoint "+catalogComputeEndpointID+" not found in project "+project)
	s.Len(unfiltered, 2)
}

func (s *CatalogSuite) TestDisabledAssociatedEndpointsLeaveAnEmptyCatalog() {
	_, err := s.service.UpdateEndpoint(s.admin, catalogComputeEndpointID, map[string]any{"enabled": false})
	s.Require().NoError(err)
	s.Require().NoError(s.service.AddProjectEndpoint(s.admin, s.fixture.Project.ID, catalogComputeEndpointID))

	catalog := s.service.Catalog(s.fixture.User.ID, s.fixture.Project.ID)
	unscoped := s.service.Catalog(s.fixture.User.ID, "")

	s.Empty(catalog)
	s.Len(unscoped, 2)
}

func (s *CatalogSuite) TestDeletingEndpointsAndProjectsForgetsAssociations() {
	project, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{"name": "filtered"}})
	s.Require().NoError(err)
	endpoint := s.createEndpoint(map[string]any{
		"interface": "public", "service_id": catalogComputeServiceID, "url": "http://compute.example",
	})
	group, err := s.service.CreateEndpointGroup(s.admin, map[string]any{
		"name": "compute", "filters": map[string]any{"service_id": catalogComputeServiceID},
	})
	s.Require().NoError(err)
	s.Require().NoError(s.service.AddProjectEndpoint(s.admin, project.ID, endpoint.ID))
	s.Require().NoError(s.service.AddProjectEndpointGroup(s.admin, group.ID, project.ID))

	s.Require().NoError(s.service.DeleteEndpoint(s.admin, endpoint.ID))
	afterEndpoint, err := s.service.ListProjectEndpoints(s.admin, project.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.service.DeleteProject(s.admin, project.ID))
	groupProjects, err := s.service.ListEndpointGroupProjects(s.admin, group.ID)
	s.Require().NoError(err)

	s.Equal([]string{catalogComputeEndpointID}, endpointIDs(afterEndpoint))
	s.Empty(groupProjects)
}

func (s *CatalogSuite) TestEndpointGroupsSelectEndpointsByFilters() {
	project := s.fixture.Project.ID
	invalid := map[string]any{"name": "bad", "filters": map[string]any{"enabled": true}}
	description := "compute endpoints"

	_, emptyErr := s.service.CreateEndpointGroup(s.admin, map[string]any{"name": "empty", "filters": map[string]any{}})
	_, invalidErr := s.service.CreateEndpointGroup(s.admin, invalid)
	group, err := s.service.CreateEndpointGroup(s.admin, map[string]any{
		"name": "compute", "filters": map[string]any{"service_id": catalogComputeServiceID, "interface": "public"},
	})
	s.Require().NoError(err)
	updated, updateErr := s.service.UpdateEndpointGroup(s.admin, group.ID, map[string]any{"description": description})
	endpoints, endpointsErr := s.service.ListEndpointGroupEndpoints(s.admin, group.ID)
	s.Require().NoError(s.service.AddProjectEndpointGroup(s.admin, group.ID, project))
	duplicate := s.service.AddProjectEndpointGroup(s.admin, group.ID, project)
	association, associationErr := s.service.GetProjectEndpointGroup(s.admin, group.ID, project)
	groups, groupsErr := s.service.ListProjectEndpointGroups(s.admin, project)
	filtered := s.service.Catalog(s.fixture.User.ID, project)
	s.Require().NoError(s.service.DeleteEndpointGroup(s.admin, group.ID))
	_, deletedErr := s.service.GetEndpointGroup(s.admin, group.ID)
	_, missingAssociation := s.service.GetProjectEndpointGroup(s.admin, group.ID, project)

	s.EqualError(emptyErr, "filters field is required and cannot be empty")
	s.EqualError(invalidErr, "Expecting to find service_id or region_id or interface in endpoint_group. "+
		"The server could not comply with the request since it is either malformed or otherwise incorrect. "+
		"The client is assumed to be in error.")
	s.Require().NoError(updateErr)
	s.Equal(domain.EndpointGroup{
		ID: group.ID, Name: "compute", Description: &description,
		Filters: domain.Attributes{"service_id": catalogComputeServiceID, "interface": "public"},
	}, updated)
	s.Require().NoError(endpointsErr)
	s.Equal([]string{catalogComputeEndpointID}, endpointIDs(endpoints))
	s.EqualError(duplicate, "Conflict occurred attempting to store project_endpoint_group - Duplicate entry.")
	s.Require().NoError(associationErr)
	s.Equal(domain.ProjectEndpointGroup{ProjectID: project, EndpointGroupID: group.ID}, association)
	s.Require().NoError(groupsErr)
	s.Require().Len(groups, 1)
	s.Require().Len(filtered, 1)
	s.Equal("compute", filtered[0].Type)
	s.EqualError(deletedErr, "Could not find Endpoint Group: "+group.ID+".")
	s.EqualError(missingAssociation, "Could not find Endpoint Group: "+group.ID+".")
}

func (s *CatalogSuite) TestEndpointGroupRegionFilterMatchesEndpointsWithoutRegion() {
	regionless := s.createEndpoint(map[string]any{
		"interface": "internal", "service_id": catalogComputeServiceID, "url": "http://compute.internal",
	})
	group, err := s.service.CreateEndpointGroup(s.admin, map[string]any{
		"name": "regionless", "filters": map[string]any{"region_id": nil},
	})
	s.Require().NoError(err)

	endpoints, err := s.service.ListEndpointGroupEndpoints(s.admin, group.ID)

	s.Require().NoError(err)
	s.Equal([]string{regionless.ID}, endpointIDs(endpoints))
}

func (s *CatalogSuite) TestPoliciesStoreBlobsAndExtras() {
	checkFailure := errors.New("schema failure")
	failing := func() error { return checkFailure }
	passing := func() error { return nil }

	_, forbidden := s.service.CreatePolicy(s.member, map[string]any{}, failing)
	_, invalid := s.service.CreatePolicy(s.admin, map[string]any{}, failing)
	created, err := s.service.CreatePolicy(s.admin, map[string]any{
		"id": "ignored", "type": "application/json", "blob": "{}", "x-team": "ops",
	}, passing)
	s.Require().NoError(err)
	_, changedID := s.service.UpdatePolicy(s.admin, created.ID, map[string]any{"id": nil}, passing)
	_, missing := s.service.UpdatePolicy(s.admin, "absent", map[string]any{"blob": "[]"}, passing)
	updated, updateErr := s.service.UpdatePolicy(s.admin, created.ID, map[string]any{"blob": "[]", "x-note": 1}, passing)
	other, err := s.service.CreatePolicy(s.admin, map[string]any{"type": "text/plain", "blob": ""}, passing)
	s.Require().NoError(err)
	listed, _, listErr := s.service.ListPolicies(s.admin, app.NewListFilters(map[string][]string{
		"type": {"text/plain"},
	}, app.PolicyListFilters...), "")
	s.Require().NoError(s.service.DeletePolicy(s.admin, other.ID))
	deleted := s.service.DeletePolicy(s.admin, other.ID)

	s.ErrorIs(forbidden, app.ErrForbidden)
	s.ErrorIs(invalid, checkFailure)
	s.NotEqual("ignored", created.ID)
	s.Equal(domain.Attributes{"x_team": "ops"}, created.Extra)
	s.EqualError(changedID, "Cannot change policy ID")
	s.EqualError(missing, "Could not find policy: absent.")
	s.Require().NoError(updateErr)
	s.Equal(domain.Policy{
		ID: created.ID, Type: "application/json", Blob: "[]", Extra: domain.Attributes{"x_team": "ops", "x-note": 1},
	}, updated)
	s.Require().NoError(listErr)
	s.Require().Len(listed, 1)
	s.Equal(other.ID, listed[0].ID)
	s.EqualError(deleted, "Could not find policy: "+other.ID+".")
}

func (s *CatalogSuite) TestEndpointPolicyFollowsEndpointRegionTreeAndService() {
	parent, err := s.service.CreateRegion(s.admin, map[string]any{"id": "parent"})
	s.Require().NoError(err)
	child, err := s.service.CreateRegion(s.admin, map[string]any{"id": "child", "parent_region_id": parent.ID})
	s.Require().NoError(err)
	endpoint := s.createEndpoint(map[string]any{
		"interface": "admin", "service_id": catalogComputeServiceID, "region_id": child.ID,
		"url": "http://compute.child",
	})
	policies := make([]domain.Policy, 3)
	for i := range policies {
		policies[i], err = s.service.CreatePolicy(s.admin, map[string]any{"type": "t", "blob": "b"},
			func() error { return nil })
		s.Require().NoError(err)
	}
	byService := domain.PolicyAssociation{PolicyID: policies[0].ID, ServiceID: catalogComputeServiceID}
	byRegion := domain.PolicyAssociation{
		PolicyID: policies[1].ID, ServiceID: catalogComputeServiceID, RegionID: parent.ID,
	}
	byEndpoint := domain.PolicyAssociation{PolicyID: policies[2].ID, EndpointID: endpoint.ID}

	_, none := s.service.PolicyForEndpoint(s.admin, endpoint.ID)
	s.Require().NoError(s.service.SetPolicyAssociation(s.admin, byService))
	fromService, err := s.service.PolicyForEndpoint(s.admin, endpoint.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.service.SetPolicyAssociation(s.admin, byRegion))
	fromRegion, err := s.service.PolicyForEndpoint(s.admin, endpoint.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.service.SetPolicyAssociation(s.admin, byEndpoint))
	fromEndpoint, err := s.service.PolicyForEndpoint(s.admin, endpoint.ID)
	s.Require().NoError(err)
	regionEndpoints, err := s.service.ListPolicyEndpoints(s.admin, policies[1].ID)
	s.Require().NoError(err)
	serviceEndpoints, err := s.service.ListPolicyEndpoints(s.admin, policies[0].ID)
	s.Require().NoError(err)
	checked := s.service.CheckPolicyAssociation(s.admin, byRegion)
	moved := byRegion
	moved.PolicyID = policies[0].ID
	s.Require().NoError(s.service.SetPolicyAssociation(s.admin, moved))
	replaced := s.service.CheckPolicyAssociation(s.admin, byRegion)
	missingRegion := s.service.SetPolicyAssociation(s.admin, domain.PolicyAssociation{
		PolicyID: policies[0].ID, ServiceID: catalogComputeServiceID, RegionID: "absent",
	})
	s.Require().NoError(s.service.DeleteEndpoint(s.admin, endpoint.ID))
	_, staleEndpoint := s.service.ListPolicyEndpoints(s.admin, policies[2].ID)

	s.EqualError(none, "No policy is associated with endpoint "+endpoint.ID+".")
	s.Equal(policies[0].ID, fromService.ID)
	s.Equal(policies[1].ID, fromRegion.ID)
	s.Equal(policies[2].ID, fromEndpoint.ID)
	s.Equal([]string{endpoint.ID}, endpointIDs(regionEndpoints))
	s.Equal([]string{catalogComputeEndpointID, endpoint.ID}, endpointIDs(serviceEndpoints))
	s.NoError(checked)
	s.EqualError(replaced, "Could not find policy association.")
	s.EqualError(missingRegion, "Could not find region: absent.")
	s.EqualError(staleEndpoint, "Could not find endpoint: "+endpoint.ID+".")
}

func endpointIDs(endpoints []domain.Endpoint) []string {
	ids := []string{}
	for _, endpoint := range endpoints {
		ids = append(ids, endpoint.ID)
	}
	return ids
}
