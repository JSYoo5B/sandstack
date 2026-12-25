package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/endpoints"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const computeEndpointID = "8adbd297bb4a4551a7fe5676a5fece03"

type tokenCatalogView struct {
	Token struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
		Catalog []struct {
			Type      string           `json:"type"`
			Name      string           `json:"name"`
			Endpoints []map[string]any `json:"endpoints"`
		} `json:"catalog"`
	} `json:"token"`
}

func memberCatalog(t *testing.T, issued []byte) tokenCatalogView {
	t.Helper()
	var view tokenCatalogView
	require.NoError(t, json.Unmarshal(issued, &view))
	return view
}

func TestGophercloudManagesRegions(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, false), t.Context()

	parent, err := regions.Create(ctx, client, regions.CreateOpts{
		ID: "RegionTwo", Description: "second", Extra: map[string]any{"email": "ops@example.test"},
	}).Extract()
	require.NoError(t, err)
	child, err := regions.Create(ctx, client, regions.CreateOpts{ParentRegionID: parent.ID}).Extract()
	require.NoError(t, err)
	pages, err := regions.List(client, regions.ListOpts{ParentRegionID: parent.ID}).AllPages(ctx)
	require.NoError(t, err)
	children, err := regions.ExtractRegions(pages)
	require.NoError(t, err)
	description := "updated"
	updated, err := regions.Update(ctx, client, parent.ID, regions.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	deleteErr := regions.Delete(ctx, client, parent.ID).ExtractErr()
	_, childErr := regions.Get(ctx, client, child.ID).Extract()
	inUseErr := regions.Delete(ctx, client, "RegionOne").ExtractErr()

	assert.Equal(t, "second", parent.Description)
	assert.Equal(t, map[string]any{"email": "ops@example.test"}, parent.Extra)
	assert.Regexp(t, keystoneID, child.ID)
	require.Len(t, children, 1)
	assert.Equal(t, child.ID, children[0].ID)
	assert.Equal(t, "updated", updated.Description)
	assert.Equal(t, map[string]any{"email": "ops@example.test"}, updated.Extra)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(childErr, http.StatusNotFound), "%v", childErr)
	assert.True(t, gophercloud.ResponseCodeIs(inUseErr, http.StatusForbidden), "%v", inUseErr)
}

func TestGophercloudManagesServicesAndEndpoints(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, false), t.Context()
	disabled := false

	service, err := services.Create(ctx, client, services.CreateOpts{
		Type: "object-store", Name: "swift", Description: "Object storage",
	}).Extract()
	require.NoError(t, err)
	pages, err := services.List(client, services.ListOpts{ServiceType: "object-store"}).AllPages(ctx)
	require.NoError(t, err)
	listedServices, err := services.ExtractServices(pages)
	require.NoError(t, err)
	endpoint, err := endpoints.Create(ctx, client, endpoints.CreateOpts{
		Availability: gophercloud.AvailabilityPublic, Name: "swift-public", Region: "RegionTwo",
		URL: "https://swift.example.test/v1/AUTH_$(project_id)s", ServiceID: service.ID,
	}).Extract()
	require.NoError(t, err)
	region, regionErr := regions.Get(ctx, client, "RegionTwo").Extract()
	pages, err = endpoints.List(client, endpoints.ListOpts{ServiceID: service.ID}).AllPages(ctx)
	require.NoError(t, err)
	listedEndpoints, err := endpoints.ExtractEndpoints(pages)
	require.NoError(t, err)
	_, issued := issueToken(t, instance, scopedPasswordRequest)
	member := memberCatalog(t, issued)
	updatedEndpoint, err := endpoints.Update(ctx, client, endpoint.ID, endpoints.UpdateOpts{
		Enabled: &disabled,
	}).Extract()
	require.NoError(t, err)
	updatedService, err := services.Update(ctx, client, service.ID, services.UpdateOpts{
		Enabled: &disabled,
	}).Extract()
	require.NoError(t, err)
	deleteErr := services.Delete(ctx, client, service.ID).ExtractErr()
	_, endpointErr := endpoints.Get(ctx, client, endpoint.ID).Extract()

	assert.Equal(t, "swift", service.Name)
	assert.Equal(t, "Object storage", service.Description)
	assert.True(t, service.Enabled)
	require.Len(t, listedServices, 1)
	assert.Equal(t, service.ID, listedServices[0].ID)
	assert.Equal(t, "RegionTwo", endpoint.RegionID)
	assert.Equal(t, "RegionTwo", endpoint.Region)
	assert.True(t, endpoint.Enabled)
	require.NoError(t, regionErr)
	assert.Empty(t, region.Description)
	require.Len(t, listedEndpoints, 1)
	assert.Equal(t, *endpoint, listedEndpoints[0])
	var swift []map[string]any
	for _, entry := range member.Token.Catalog {
		if entry.Type == "object-store" {
			assert.Equal(t, "swift", entry.Name)
			swift = entry.Endpoints
		}
	}
	require.Len(t, swift, 1)
	assert.Equal(t, map[string]any{
		"id": endpoint.ID, "interface": "public", "name": "swift-public", "region": "RegionTwo",
		"region_id": "RegionTwo", "url": "https://swift.example.test/v1/AUTH_" + member.Token.Project.ID,
	}, swift[0])
	assert.False(t, updatedEndpoint.Enabled)
	assert.False(t, updatedService.Enabled)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(endpointErr, http.StatusNotFound), "%v", endpointErr)
}

func TestBootstrapEndpointsFollowRequestHost(t *testing.T) {
	const origin = "https://identity.example.test"
	instance := startServer(t, origin)
	admin := issueAdminToken(t, instance, "").ID

	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/endpoints/"+computeEndpointID, "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"endpoint":{"id":"`+computeEndpointID+`","interface":"public",`+
		`"region":"RegionOne","region_id":"RegionOne","service_id":"f1746a2a9de3473aa728b42dd5da3c7d",`+
		`"url":"`+origin+`/compute/v2.1","enabled":true,`+
		`"links":{"self":"`+origin+identityPath+`/endpoints/`+computeEndpointID+`"}}}`, string(data))

	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/endpoints/"+computeEndpointID,
		`{"endpoint":{"url":"http://compute.example.test/v2.1/$(tenant_id)s"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	_, issued := issueToken(t, instance, scopedPasswordRequest)
	member := memberCatalog(t, issued)
	for _, entry := range member.Token.Catalog {
		if entry.Type == "compute" {
			require.Len(t, entry.Endpoints, 1)
			assert.Equal(t, "http://compute.example.test/v2.1/"+member.Token.Project.ID, entry.Endpoints[0]["url"])
		}
	}
}

func TestSystemTokenFindsComputeAndBlockStorageInItsCatalog(t *testing.T) {
	instance := startServer(t, "")
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID

	status, _, data := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": system, "X-Subject-Token": system})
	volumeStatus, _, volumes := request(t, instance, http.MethodGet, volumePath+"/volumes/detail?all_tenants=1", "",
		map[string]string{"X-Auth-Token": system})

	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, string(data), `"`+instance.URL+computePath+`"`)
	assert.Contains(t, string(data), `"`+instance.URL+volumePath+`"`)
	assert.Equal(t, http.StatusOK, volumeStatus, "%s", volumes)
	assert.Contains(t, string(volumes), fixtureVolumeID)
}

func TestRegionWireBodiesAndErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	self := instance.URL + identityPath + "/regions/"

	status, data := keystoneRequest(t, instance, admin, http.MethodPut, "/regions/RegionTwo",
		`{"region":{"description":null,"parent_region_id":"RegionOne","x-y":1}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	assert.JSONEq(t, `{"region":{"id":"RegionTwo","description":"","parent_region_id":"RegionOne",`+
		`"x_y":1,"links":{"self":"`+self+`RegionTwo"}}}`, string(data))

	for name, test := range map[string]struct {
		method, path, body string
		status             int
		message            string
	}{
		"duplicate": {
			http.MethodPost, "/regions", `{"region":{"id":"RegionTwo"}}`, http.StatusConflict,
			"Conflict occurred attempting to store region - Duplicate ID, RegionTwo..",
		},
		"conflicting put": {
			http.MethodPut, "/regions/RegionThree", `{"region":{"id":"RegionFour"}}`, http.StatusBadRequest,
			`Conflicting region IDs specified: "RegionThree" != "RegionFour"`,
		},
		"missing parent": {
			http.MethodPost, "/regions", `{"region":{"parent_region_id":"nowhere"}}`, http.StatusNotFound,
			"Could not find region: nowhere.",
		},
		"circular parent": {
			http.MethodPatch, "/regions/RegionOne", `{"region":{"parent_region_id":"RegionTwo"}}`,
			http.StatusBadRequest,
			"The specified parent region RegionOne would create a circular region hierarchy.",
		},
		"changed id": {
			http.MethodPatch, "/regions/RegionTwo", `{"region":{"id":"other"}}`, http.StatusBadRequest,
			"Cannot change ID",
		},
		"empty update": {
			http.MethodPatch, "/regions/RegionTwo", `{"region":{}}`, http.StatusBadRequest,
			"Invalid input for field/attribute region. Value: {}. {} should be non-empty",
		},
		"in use": {
			http.MethodDelete, "/regions/RegionOne", "", http.StatusForbidden,
			"Unable to delete region RegionOne because it or its child regions have associated endpoints.",
		},
		"unknown query": {
			http.MethodGet, "/regions?limit=1", "", http.StatusBadRequest,
			"Additional properties are not allowed ('limit' was unexpected)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(data, &body))
			assert.Equal(t, test.message, body.Error.Message)
		})
	}
}

func TestCatalogAdministrationWireErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, _ := issueToken(t, instance, scopedPasswordRequest)
	suffix := " The server could not comply with the request since it is either malformed or otherwise " +
		"incorrect. The client is assumed to be in error."

	for name, test := range map[string]struct {
		token, method, path, body string
		status                    int
		message                   string
	}{
		"member creates region": {
			member, http.MethodPost, "/regions", `{"region":{}}`, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:create_region.",
		},
		"member creates service": {
			member, http.MethodPost, "/services", `{"service":{"type":"x"}}`, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:create_service.",
		},
		"service without type": {
			admin, http.MethodPost, "/services", `{"service":{"name":"x"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute service. Value: {'name': 'x'}. 'type' is a required property",
		},
		"service without body": {
			admin, http.MethodPost, "/services", `{}`, http.StatusInternalServerError,
			"An unexpected error prevented the server from fulfilling your request.",
		},
		"unknown service": {
			admin, http.MethodGet, "/services/missing", "", http.StatusNotFound,
			"Could not find service: missing.",
		},
		"endpoint template": {
			admin, http.MethodPost, "/endpoints",
			`{"endpoint":{"interface":"public","service_id":"x","url":"http://h/$(domain_id)s"}}`,
			http.StatusBadRequest, "Cannot create an endpoint with an invalid URL: http://h/$(domain_id)s.",
		},
		"endpoint service": {
			admin, http.MethodPost, "/endpoints",
			`{"endpoint":{"interface":"public","service_id":"missing","url":"http://h"}}`,
			http.StatusBadRequest, "Expecting to find endpoint service_id in service table." + suffix,
		},
		"endpoint interface": {
			admin, http.MethodGet, "/endpoints?interface=private", "", http.StatusBadRequest,
			"Invalid input for field/attribute interface. Value: private. 'private' is not one of " +
				"['admin', 'internal', 'public']",
		},
		"endpoint url": {
			admin, http.MethodPost, "/endpoints",
			`{"endpoint":{"interface":"public","service_id":"x","url":"relative"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute url. Value: relative. 'relative' does not match " +
				"'^[a-zA-Z0-9+.-]+:.+'",
		},
		"unknown endpoint": {
			admin, http.MethodDelete, "/endpoints/missing", "", http.StatusNotFound,
			"Could not find endpoint: missing.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, test.token, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(data, &body))
			assert.Equal(t, test.message, body.Error.Message)
		})
	}

	status, data := keystoneRequest(t, instance, member, http.MethodGet, "/regions/RegionOne", "")
	assert.Equal(t, http.StatusOK, status, "%s", data)
}
