package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type identityPage struct {
	Projects  []struct{ ID, Name string } `json:"projects"`
	Domains   []struct{ ID, Name string } `json:"domains"`
	Truncated *bool                       `json:"truncated"`
	Links     struct {
		Self string  `json:"self"`
		Next *string `json:"next"`
	} `json:"links"`
}

func (p identityPage) ids() []string {
	ids := []string{}
	for _, record := range append(p.Projects, p.Domains...) {
		ids = append(ids, record.ID)
	}
	return ids
}

func TestKeystoneProjectAndDomainPaginationOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, name := range []string{"alpha", "beta", "gamma"} {
		createWireProject(t, instance, admin, `{"project":{"name":"`+name+`"}}`)
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/domains",
			`{"domain":{"name":"`+name+`"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	list := func(t *testing.T, path string) identityPage {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var page identityPage
		require.NoError(t, json.Unmarshal(data, &page))
		return page
	}

	for _, collection := range []string{"/projects", "/domains"} {
		t.Run(collection, func(t *testing.T) {
			all := list(t, collection)
			ids := all.ids()
			require.GreaterOrEqual(t, len(ids), 4)
			require.True(t, slices.IsSorted(ids))

			first := list(t, collection+"?limit=2")
			after := list(t, collection+"?marker="+ids[0])
			zero := list(t, collection+"?limit=0")
			empty := list(t, collection+"?limit=&marker=")

			assert.Nil(t, all.Truncated)
			assert.Equal(t, ids[:2], first.ids())
			require.NotNil(t, first.Truncated)
			require.NotNil(t, first.Links.Next)
			assert.Equal(t, instance.URL+identityPath+collection+"?limit=2&marker="+ids[1], *first.Links.Next)
			assert.Equal(t, ids[1:], after.ids())
			assert.Nil(t, after.Truncated)
			assert.Nil(t, after.Links.Next)
			assert.Equal(t, ids, zero.ids())
			require.NotNil(t, zero.Truncated)
			require.NotNil(t, zero.Links.Next)
			assert.Equal(t, instance.URL+identityPath+collection+"?limit=0&marker="+ids[len(ids)-1], *zero.Links.Next)
			assert.Equal(t, ids, empty.ids())

			status, data := keystoneRequest(t, instance, admin, http.MethodGet, collection+"?marker=missing", "")
			assert.Equal(t, http.StatusNotFound, status)
			assert.JSONEq(t,
				`{"error":{"code":404,"title":"Not Found","message":"Marker missing could not be found."}}`,
				string(data))
			for _, limit := range []string{"many", "-1"} {
				status, _ = keystoneRequest(t, instance, admin, http.MethodGet, collection+"?limit="+limit, "")
				assert.Equal(t, http.StatusInternalServerError, status, limit)
			}
			status, _ = keystoneRequest(t, instance, memberProjectToken(t, instance), http.MethodGet,
				collection+"?limit=many", "")
			assert.Equal(t, http.StatusForbidden, status)
		})
	}

	t.Run("case sensitive filters apply after the page", func(t *testing.T) {
		for _, collection := range []string{"/projects", "/domains"} {
			page := list(t, collection+"?limit=1&name__startswith=no-such")

			assert.Empty(t, page.ids(), collection)
			assert.NotNil(t, page.Truncated, collection)
			assert.Nil(t, page.Links.Next, collection)
		}
	})
}

func TestKeystoneUserProjectLimitOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	path := "/users/" + tokenUserID(t, provider) + "/projects"

	for _, test := range []struct {
		query     string
		count     int
		truncated bool
	}{
		{query: "?limit=1", count: 1},
		{query: "?limit=0", truncated: true},
		{query: "?marker=missing", count: 1},
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path+test.query, "")

		require.Equal(t, http.StatusOK, status, "%s", data)
		var page identityPage
		require.NoError(t, json.Unmarshal(data, &page))
		assert.Len(t, page.Projects, test.count, test.query)
		assert.Equal(t, test.truncated, page.Truncated != nil, test.query)
		assert.Nil(t, page.Links.Next, test.query)
	}
}

func TestGophercloudFollowsProjectPages(t *testing.T) {
	instance := startServer(t, "")
	client := adminIdentityClient(t, instance)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		_, err := projects.Create(t.Context(), client, projects.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
	}
	all, err := projects.List(client, nil).AllPages(t.Context())
	require.NoError(t, err)
	expected, err := projects.ExtractProjects(all)
	require.NoError(t, err)

	pages := 0
	listed := []projects.Project{}
	err = projects.List(client, limitedProjects("limit=2")).EachPage(t.Context(),
		func(_ context.Context, page pagination.Page) (bool, error) {
			pages++
			current, err := projects.ExtractProjects(page)
			listed = append(listed, current...)
			return true, err
		})

	require.NoError(t, err)
	assert.Equal(t, expected, listed)
	assert.GreaterOrEqual(t, pages, 2)
}

type limitedProjects string

func (q limitedProjects) ToProjectListQuery() (string, error) { return "?" + string(q), nil }
