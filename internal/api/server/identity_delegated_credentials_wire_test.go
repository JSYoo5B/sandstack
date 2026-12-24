package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type delegatedCredentialOwner struct {
	token, userID, projectID string
}

func issueDelegatedCredentialOwner(t *testing.T, instance *httptest.Server) delegatedCredentialOwner {
	t.Helper()
	token, data := issueToken(t, instance, scopedPasswordRequest)
	var issued struct {
		Token struct {
			User    struct{ ID string } `json:"user"`
			Project struct{ ID string } `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &issued))
	return delegatedCredentialOwner{token, issued.Token.User.ID, issued.Token.Project.ID}
}

func (o delegatedCredentialOwner) path() string {
	return "/users/" + o.userID + "/application_credentials"
}

func createDescribedRole(t *testing.T, instance *httptest.Server, admin string) string {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/roles",
		`{"role":{"name":"deployer","description":"Deploys","team":"ci"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Role struct{ ID string } `json:"role"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Role.ID
}

// Keystone resolves each stored role ID through the role API on every read.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/core.py#L104-L123
func TestApplicationCredentialRendersCurrentRoles(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := issueDelegatedCredentialOwner(t, instance)
	roleID := createDescribedRole(t, instance, admin)
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+owner.projectID+"/users/"+owner.userID+"/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	owner = issueDelegatedCredentialOwner(t, instance)

	createStatus, createBody := keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
		`{"application_credential":{"name":"deploy","roles":[{"id":"`+roleID+`"}]}}`)
	require.Equal(t, http.StatusCreated, createStatus, "%s", createBody)
	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/roles/"+roleID,
		`{"role":{"name":"releaser"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	listStatus, listBody := keystoneRequest(t, instance, owner.token, http.MethodGet, owner.path(), "")

	type credential struct {
		ID    string            `json:"id"`
		Roles []json.RawMessage `json:"roles"`
	}
	var created struct {
		Credential credential `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(createBody, &created))
	require.Len(t, created.Credential.Roles, 1)
	assert.JSONEq(t, `{"id":"`+roleID+`","name":"deployer","domain_id":null,"description":"Deploys",`+
		`"options":{},"team":"ci"}`, string(created.Credential.Roles[0]))
	require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
	var listed struct {
		Credentials []credential `json:"application_credentials"`
	}
	require.NoError(t, json.Unmarshal(listBody, &listed))
	require.Len(t, listed.Credentials, 1)
	require.Len(t, listed.Credentials[0].Roles, 1)
	assert.JSONEq(t, `{"id":"`+roleID+`","name":"releaser","domain_id":null,"description":"Deploys",`+
		`"options":{},"team":"ci"}`, string(listed.Credentials[0].Roles[0]))

	read, err := applicationcredentials.Get(t.Context(),
		identityClient(t, authenticate(t, instance), instance.URL), owner.userID, created.Credential.ID).Extract()

	require.NoError(t, err)
	assert.Equal(t, []applicationcredentials.Role{{ID: roleID, Name: "releaser"}}, read.Roles)
}

// Deleting a role removes only the credentials of directly assigned users, so
// a credential backed by a group grant keeps the ID of the missing role.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L97-L112
func TestApplicationCredentialWithDeletedGroupRole(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := issueDelegatedCredentialOwner(t, instance)
	roleID := createDescribedRole(t, instance, admin)
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups", `{"group":{"name":"deployers"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var group struct {
		Group struct{ ID string } `json:"group"`
	}
	require.NoError(t, json.Unmarshal(data, &group))
	for _, path := range []string{
		"/groups/" + group.Group.ID + "/users/" + owner.userID,
		"/projects/" + owner.projectID + "/groups/" + group.Group.ID + "/roles/" + roleID,
	} {
		status, data = keystoneRequest(t, instance, admin, http.MethodPut, path, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	owner = issueDelegatedCredentialOwner(t, instance)
	status, data = keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
		`{"application_credential":{"name":"deploy","roles":[{"id":"`+roleID+`"}]}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Credential struct{ ID string } `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	status, data = keystoneRequest(t, instance, admin, http.MethodDelete, "/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	owner = issueDelegatedCredentialOwner(t, instance)

	readStatus, readBody := keystoneRequest(t, instance, owner.token, http.MethodGet,
		owner.path()+"/"+created.Credential.ID, "")
	listStatus, listBody := keystoneRequest(t, instance, owner.token, http.MethodGet, owner.path(), "")
	deleteStatus, deleteBody := keystoneRequest(t, instance, owner.token, http.MethodDelete,
		owner.path()+"/"+created.Credential.ID, "")

	assert.Equal(t, http.StatusNotFound, readStatus)
	assert.Contains(t, string(readBody), "Could not find role: "+roleID+".")
	assert.Equal(t, http.StatusNotFound, listStatus)
	assert.Contains(t, string(listBody), "Could not find role: "+roleID+".")
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleteBody)
}

// The schema requires no access rule member, but the driver indexes service,
// path, and method whenever the ID names no stored rule.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/backends/sql.py#L169-L189
func TestApplicationCredentialRefusesIncompleteAccessRules(t *testing.T) {
	for name, rule := range map[string]string{
		"without service":    `{"path":"/v2.1/servers","method":"GET"}`,
		"without path":       `{"service":"compute","method":"GET"}`,
		"without method":     `{"service":"compute","path":"/v2.1/servers"}`,
		"unknown rule by ID": `{"id":"unknown"}`,
	} {
		t.Run(name, func(t *testing.T) {
			instance := startServer(t, "")
			owner := issueDelegatedCredentialOwner(t, instance)

			status, data := keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
				`{"application_credential":{"name":"ruled","access_rules":[`+rule+`]}}`)
			listStatus, listBody := keystoneRequest(t, instance, owner.token, http.MethodGet, owner.path(), "")

			assert.Equal(t, http.StatusInternalServerError, status, "%s", data)
			assert.Contains(t, string(data),
				"An unexpected error prevented the server from fulfilling your request.")
			require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
			assert.Contains(t, string(listBody), `"application_credentials":[]`)
		})
	}
}

// Application credentials and trusts read expires_at with timeutils.parse_isotime.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/utils.py#L361-L370
func TestDelegationExpirationForms(t *testing.T) {
	instance := startServer(t, "")
	owner := issueDelegatedCredentialOwner(t, instance)
	parties := wireTrustSetup(t, instance)
	for _, test := range []struct {
		value, clock string
	}{
		{"20991231T235900", "2099-12-31T23:59:00.000000"},
		{"2099-12-31T22:59", "2099-12-31T22:59:00.000000"},
		{"2099-12-31 23", "2099-12-31T23:00:00.000000"},
		{"2099-12-31T23:59:01,5Z", "2099-12-31T23:59:01.500000"},
		{"2099-12-31", ""},
		{"2099-12-31T23:59:00+09:00", ""},
	} {
		t.Run(test.value, func(t *testing.T) {
			credentialStatus, credentialBody := keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
				`{"application_credential":{"name":"at `+test.value+`","expires_at":"`+test.value+`"}}`)
			trustStatus, trustBody := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath,
				parties.body(`,"expires_at":"`+test.value+`"`))

			if test.clock == "" {
				assert.Equal(t, http.StatusBadRequest, credentialStatus, "%s", credentialBody)
				assert.Contains(t, string(credentialBody), "Timestamp not in expected format.")
				assert.Equal(t, http.StatusBadRequest, trustStatus, "%s", trustBody)
				assert.Contains(t, string(trustBody), "Timestamp not in expected format.")
				return
			}
			assert.Equal(t, http.StatusCreated, credentialStatus, "%s", credentialBody)
			assert.Contains(t, string(credentialBody), `"expires_at":"`+test.clock+`"`)
			assert.Equal(t, http.StatusCreated, trustStatus, "%s", trustBody)
			assert.Contains(t, string(trustBody), `"expires_at":"`+test.clock+`Z"`)
		})
	}
}

// The project lookup also finds the project that acts as a domain.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/users.py#L473-L503
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/backends/sql.py#L41-L49
func TestEC2CredentialForADomainActingProject(t *testing.T) {
	instance := startServer(t, "")
	owner := issueDelegatedCredentialOwner(t, instance)

	status, data := keystoneRequest(t, instance, owner.token, http.MethodPost,
		"/users/"+owner.userID+"/credentials/OS-EC2", `{"tenant_id":"default"}`)
	created, err := ec2credentials.Create(t.Context(), identityClient(t, authenticate(t, instance), instance.URL),
		owner.userID, ec2credentials.CreateOpts{TenantID: "default"}).Extract()

	assert.Equal(t, http.StatusCreated, status, "%s", data)
	assert.Contains(t, string(data), `"tenant_id":"default"`)
	require.NoError(t, err)
	assert.Equal(t, "default", created.TenantID)
}
