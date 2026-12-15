package conformance

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityEC2TokenExchange(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	projectID := fixture.project(t, "ec2-exchange", "")
	userID := fixture.user(t, "ec2-owner")
	serviceUser := fixture.user(t, "ec2-service")
	require.NoError(t, roles.Assign(ctx, admin, fixture.memberID,
		roles.AssignOpts{UserID: userID, ProjectID: projectID}).ExtractErr())
	pages, err := roles.List(admin, roles.ListOpts{Name: "service"}).AllPages(ctx)
	require.NoError(t, err)
	serviceRoles, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	serviceRole := ""
	for _, role := range serviceRoles {
		if role.DomainID == "" {
			serviceRole = role.ID
		}
	}
	require.NotEmpty(t, serviceRole)
	env.Alias(serviceRole, "ec2-service-role")
	require.NoError(t, roles.Assign(ctx, admin, serviceRole,
		roles.AssignOpts{UserID: serviceUser, ProjectID: projectID}).ExtractErr())
	ownerToken, err := fixture.token("ec2-owner", userID, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	owner := identityClientWithToken(admin, ownerToken)
	serviceToken, err := fixture.token("ec2-service", serviceUser, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	service := identityClientWithToken(admin, serviceToken)
	credential, err := ec2credentials.Create(ctx, owner, userID,
		ec2credentials.CreateOpts{TenantID: projectID}).Extract()
	require.NoError(t, err)
	env.Alias(credential.Access, "exchange-ec2-access")
	env.Alias(credential.Secret, "exchange-ec2-secret")
	env.Cleanup("exchange EC2 credential", func(ctx context.Context) error {
		return ec2credentials.Delete(ctx, owner, userID, credential.Access).ExtractErr()
	})
	readCredential, err := ec2credentials.Get(ctx, owner, userID, credential.Access).Extract()
	require.NoError(t, err)
	assert.Equal(t, credential.Access, readCredential.Access)
	assert.Equal(t, projectID, readCredential.TenantID)

	at := time.Now().UTC().Truncate(time.Second)
	env.Alias(at.Format(time.RFC3339), "ec2-request-timestamp")
	env.Alias(at.Format(ec2tokens.EC2CredentialsTimestampFormatV4), "ec2-request-timestamp")
	bodyHash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	options := []*ec2tokens.AuthOptions{
		{
			Access: credential.Access, Secret: credential.Secret,
			Host: "conformance.example.test", Path: "/", Verb: "GET",
			Params: map[string]string{
				"SignatureVersion": "2", "SignatureMethod": ec2tokens.EC2CredentialsHmacSha256V2,
				"Timestamp": at.Format(time.RFC3339), "Action": "DescribeInstances",
			},
		},
		{
			Access: credential.Access, Secret: credential.Secret,
			Host: "conformance.example.test", Path: "/", Verb: "GET",
			Region: "conformance-region", Service: "ec2", Timestamp: &at, BodyHash: &bodyHash,
			Params: map[string]string{"Action": "DescribeInstances"},
			Headers: map[string]string{
				"Host": "conformance.example.test", "X-Amz-Date": at.Format(ec2tokens.EC2CredentialsTimestampFormatV4),
				"X-Amz-SignedHeaders": "host;x-amz-date",
			},
		},
	}
	// Compute the SDK's deterministic signatures once to register aliases;
	// Create sends the same signed requests through the actual client path.
	for i, opts := range options {
		body, err := opts.ToTokenV3CreateMap(nil)
		require.NoError(t, err)
		signed := body["credentials"].(map[string]any)
		label := []string{"v2", "v4"}[i]
		switch signature := signed["signature"].(type) {
		case []byte:
			env.Alias(base64.StdEncoding.EncodeToString(signature), "ec2-"+label+"-signature")
		case string:
			env.Alias(signature, "ec2-"+label+"-signature")
		}
		if headers, ok := signed["headers"].(map[string]string); ok {
			env.Alias(headers["Authorization"], "ec2-"+label+"-authorization")
		}
	}
	assert.True(t, gophercloud.ResponseCodeIs(ec2tokens.Create(ctx, owner, options[0]).Err, http.StatusForbidden))
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.Create(ctx, identityClientWithToken(admin, ""), options[0]).Err, http.StatusUnauthorized))

	var issued []string
	for i, caller := range []*gophercloud.ServiceClient{admin, service} {
		result := ec2tokens.Create(ctx, caller, options[i])
		require.NoError(t, result.Err)
		id, err := result.ExtractTokenID()
		require.NoError(t, err)
		require.NotEmpty(t, id)
		env.Alias(id, []string{"ec2-v2-token", "ec2-v4-token"}[i])
		issued = append(issued, id)
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, userID, user.ID)
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, projectID, project.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"member", "reader"}, tokenRoleNames(actualRoles))
		var body struct {
			Methods []string `json:"methods"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.Equal(t, []string{"ec2credential"}, body.Methods)
		client := identityClientWithToken(admin, id)
		_, err = users.Get(ctx, client, userID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		_, err = ec2credentials.Get(ctx, client, userID, credential.Access).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		_, err = ec2credentials.List(client, userID).AllPages(ctx)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		_, err = applicationcredentials.Create(ctx, client, userID, applicationcredentials.CreateOpts{
			Name: env.Name("blocked-ec2-delegation"),
		}).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	}

	require.NoError(t, ec2credentials.Delete(ctx, owner, userID, credential.Access).ExtractErr())
	_, err = ec2credentials.Get(ctx, owner, userID, credential.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	for _, id := range issued {
		result := tokens.Get(ctx, admin, id)
		require.NoError(t, result.Err, "deleting a plain EC2 credential does not revoke its issued token")
		_, err = users.Get(ctx, identityClientWithToken(admin, id), userID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	}
	for _, opts := range options {
		err = ec2tokens.Create(ctx, admin, opts).Err
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}
