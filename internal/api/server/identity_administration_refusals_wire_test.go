package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityErrorMessage(t *testing.T, data []byte) string {
	t.Helper()
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(data, &body), "%s", data)
	return body.Error.Message
}

// The conflict handler reads the domain from the submitted attributes, and an
// update submits only the changes.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L589-L614
func TestRenamingAGroupToATakenNameNamesTheDomainOnlyWhenSubmitted(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	_, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "taken"}).Extract()
	require.NoError(t, err)
	renamed, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "renamed"}).Extract()
	require.NoError(t, err)

	const conflict = "Conflict occurred attempting to store group - Duplicate entry found with name taken"
	for body, message := range map[string]string{
		`{"group":{"name":"taken"}}`:                         conflict + ".",
		`{"group":{"name":" taken "}}`:                       conflict + ".",
		`{"group":{"name":"taken","domain_id":"default"}}`:   conflict + " at domain ID default.",
		`{"group":{"name":"taken","description":"changed"}}`: conflict + ".",
	} {
		status, data := keystoneRequest(t, instance, client.TokenID, http.MethodPatch, "/groups/"+renamed.ID, body)
		assert.Equal(t, http.StatusConflict, status, body)
		assert.Equal(t, message, identityErrorMessage(t, data), body)
	}

	_, err = groups.Update(t.Context(), client, renamed.ID, groups.UpdateOpts{Name: "taken"}).Extract()
	var refused gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, http.StatusConflict, refused.Actual)
	assert.Equal(t, conflict+".", identityErrorMessage(t, refused.Body))
	kept, err := groups.Get(t.Context(), client, renamed.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "renamed", kept.Name)
	assert.Empty(t, kept.Description)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L106-L111
func TestCreatingADomainProjectRefusesTheReservedFederatedName(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	_, reference := keystoneRequest(t, instance, client.TokenID, http.MethodPost, "/domains",
		`{"domain":{"name":"Federated"}}`)

	for _, body := range []string{
		`{"project":{"name":"Federated","is_domain":true}}`,
		`{"project":{"name":" fEDERATED ","is_domain":true}}`,
		`{"project":{"name":"Federated","is_domain":true,"parent_id":"default"}}`,
	} {
		status, data := keystoneRequest(t, instance, client.TokenID, http.MethodPost, "/projects", body)
		assert.Equal(t, http.StatusInternalServerError, status, body)
		assert.JSONEq(t, string(reference), string(data), body)
	}

	isDomain := true
	_, err := projects.Create(t.Context(), client, projects.CreateOpts{Name: "federated", IsDomain: &isDomain}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusInternalServerError), "%v", err)
	regular, err := projects.Create(t.Context(), client, projects.CreateOpts{Name: "Federated"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "Federated", regular.Name)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L1246-L1256
func TestDomainConfigReportsTheFirstSubmittedInvalidEntry(t *testing.T) {
	instance, admin, id := newDomainConfigWireFixture(t)
	path := "/domains/" + id + "/config"
	status, data := keystoneRequest(t, instance, admin, http.MethodPut, path,
		`{"config":{"identity":{"driver":"sql"},"ldap":{"url":"ldap://directory.example.test"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	for _, test := range []struct{ method, suffix, body, reason string }{
		{
			http.MethodPut, "", `{"config":{"ldap":{"url":"x","zeta":1,"alpha":2,"beta":3,"gamma":4}}}`,
			"Option zeta in group ldap is not supported for domain specific configurations",
		},
		{
			http.MethodPatch, "", `{"config":{"second":{"a":1},"identity":{},"first":{"b":1},"ldap":{"c":1}}}`,
			"Group second is not supported for domain specific configurations",
		},
		{
			http.MethodPatch, "/ldap", `{"config":{"ldap":{"url":"x","second":1,"first":2},"other":{"a":1}}}`,
			"Option second in group ldap is not supported for domain specific configurations",
		},
		{
			http.MethodPatch, "/ldap/url", `{"config":{"url":"x","second":1,"first":2,"third":3}}`,
			"Option second in group ldap is not supported for domain specific configurations",
		},
	} {
		for range 20 {
			status, data := keystoneRequest(t, instance, admin, test.method, path+test.suffix, test.body)
			require.Equal(t, http.StatusForbidden, status, "%s", data)
			require.Equal(t, "Invalid domain specific configuration: "+test.reason+".", identityErrorMessage(t, data))
		}
	}
}
