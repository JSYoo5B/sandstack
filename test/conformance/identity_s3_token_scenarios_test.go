package conformance

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityS3TokenExchange(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	projectID := fixture.project(t, "s3-exchange", "")
	userID := fixture.user(t, "s3-owner")
	serviceUser := fixture.user(t, "s3-service")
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
	env.Alias(serviceRole, "s3-service-role")
	require.NoError(t, roles.Assign(ctx, admin, serviceRole,
		roles.AssignOpts{UserID: serviceUser, ProjectID: projectID}).ExtractErr())
	ownerToken, err := fixture.token("s3-owner", userID, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	owner := identityClientWithToken(admin, ownerToken)
	serviceToken, err := fixture.token("s3-service", serviceUser, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	service := identityClientWithToken(admin, serviceToken)
	credential, err := ec2credentials.Create(ctx, owner, userID,
		ec2credentials.CreateOpts{TenantID: projectID}).Extract()
	require.NoError(t, err)
	env.Alias(credential.Access, "s3-ec2-access")
	env.Alias(credential.Secret, "s3-ec2-secret")
	env.Cleanup("S3 exchange EC2 credential", func(ctx context.Context) error {
		return ec2credentials.Delete(ctx, owner, userID, credential.Access).ExtractErr()
	})
	catalog, err := tokens.Get(ctx, admin, ownerToken).ExtractServiceCatalog()
	require.NoError(t, err)
	at := time.Now().UTC().Truncate(time.Second)
	stale := at.Add(-24 * time.Hour)
	env.Alias(at.Format(time.RFC3339), "s3-current-timestamp")
	env.Alias(stale.Format(time.RFC3339), "s3-stale-timestamp")
	legacy := func(label string, timestamp time.Time) *ec2tokens.AuthOptions {
		payload := []byte("GET\n\n\n" + timestamp.Format(http.TimeFormat) + "\n/conformance-bucket/object")
		signer := hmac.New(sha1.New, []byte(credential.Secret))
		_, err := signer.Write(payload)
		require.NoError(t, err)
		signature := signer.Sum(nil)
		env.Alias(base64.StdEncoding.EncodeToString(payload), "s3-"+label+"-payload")
		env.Alias(base64.StdEncoding.EncodeToString(signature), "s3-"+label+"-signature")
		return &ec2tokens.AuthOptions{Access: credential.Access, Token: payload, Signature: signature}
	}
	legacyOpts := legacy("legacy", at)
	staleOpts := legacy("stale", stale)
	bodyHash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	v4Opts := &ec2tokens.AuthOptions{
		Access: credential.Access, Secret: credential.Secret, Host: "conformance.example.test",
		Path: "/conformance-bucket/object", Verb: "GET", Service: "s3", Region: "conformance-region",
		Timestamp: &at, BodyHash: &bodyHash, Params: map[string]string{},
		Headers: map[string]string{
			"Host": "conformance.example.test", "X-Amz-Date": at.Format(ec2tokens.EC2CredentialsTimestampFormatV4),
			"X-Amz-SignedHeaders": "host;x-amz-date",
		},
	}
	prepared, err := v4Opts.ToTokenV3CreateMap(nil)
	require.NoError(t, err)
	v4Body := prepared["credentials"].(map[string]any)
	env.Alias(base64.StdEncoding.EncodeToString(v4Body["token"].([]byte)), "s3-v4-payload")
	env.Alias(v4Body["signature"].(string), "s3-v4-signature")
	checkResult := func(result tokens.CreateResult) {
		t.Helper()
		require.NoError(t, result.Err)
		id, err := result.ExtractTokenID()
		require.NoError(t, err)
		assert.Empty(t, id, "S3 exchange does not expose the generated Identity token ID")
		assert.Empty(t, result.Header.Get("X-Subject-Token"))
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, userID, user.ID)
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, projectID, project.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"member", "reader"}, tokenRoleNames(actualRoles))
		actualCatalog, err := result.ExtractServiceCatalog()
		require.NoError(t, err)
		assert.ElementsMatch(t, catalog.Entries, actualCatalog.Entries)
		var body struct {
			Methods []string `json:"methods"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.Equal(t, []string{"ec2credential"}, body.Methods)
	}
	checkResult(ec2tokens.ValidateS3Token(ctx, admin, legacyOpts))
	checkResult(ec2tokens.ValidateS3Token(ctx, service, v4Opts))
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.ValidateS3Token(ctx, owner, legacyOpts).Err, http.StatusForbidden))
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.ValidateS3Token(ctx, identityClientWithToken(admin, ""), legacyOpts).Err, http.StatusUnauthorized))
	badSignature := *legacyOpts
	badSignature.Signature = []byte("incorrect-signature")
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.ValidateS3Token(ctx, admin, &badSignature).Err, http.StatusUnauthorized))
	unknown := *legacyOpts
	unknown.Access = env.Name("missing-s3-access")
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.ValidateS3Token(ctx, admin, &unknown).Err, http.StatusNotFound))
	assert.True(t, gophercloud.ResponseCodeIs(
		ec2tokens.ValidateS3Token(ctx, admin, staleOpts).Err, http.StatusUnauthorized))

	// The SDK strips optional request metadata. Raw requests retain it to check
	// source-defined timestamp precedence over the signed payload's date.
	explicitTimestamp := func(opts *ec2tokens.AuthOptions, timestamp time.Time, status int) tokens.CreateResult {
		t.Helper()
		body := map[string]any{"credentials": map[string]any{
			"access": credential.Access, "token": opts.Token, "signature": opts.Signature,
			"params": map[string]string{"Timestamp": timestamp.Format(time.RFC3339)},
		}}
		var responseBody map[string]any
		response, err := admin.Post(ctx, admin.ServiceURL("s3tokens"), body, &responseBody,
			&gophercloud.RequestOpts{OkCodes: []int{status}})
		require.NoError(t, err)
		var result tokens.CreateResult
		result.Body = responseBody
		result.Header = response.Header
		return result
	}
	checkResult(explicitTimestamp(staleOpts, at, http.StatusOK))
	explicitTimestamp(legacyOpts, stale, http.StatusUnauthorized)

	require.NoError(t, ec2credentials.Delete(ctx, owner, userID, credential.Access).ExtractErr())
	for _, opts := range []*ec2tokens.AuthOptions{legacyOpts, v4Opts} {
		err = ec2tokens.ValidateS3Token(ctx, admin, opts).Err
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}
