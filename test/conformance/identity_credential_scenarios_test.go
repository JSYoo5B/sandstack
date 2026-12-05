package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *grantFixture) memberClient(t *testing.T, suffix string) (string, string, *gophercloud.ServiceClient) {
	project := f.project(t, suffix, "")
	user := f.user(t, suffix)
	require.NoError(t, roles.Assign(f.env.Ctx(), f.admin, f.memberID, roles.AssignOpts{
		UserID: user, ProjectID: project,
	}).ExtractErr())
	token, err := f.token(suffix, user, tokens.Scope{ProjectID: project})
	require.NoError(t, err)
	return user, project, identityClientWithToken(f.admin, token)
}

func identityCredentialsAdmin(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	user, project, member := fixture.memberClient(t, "credential")
	access := env.Name("access")

	cert, err := credentials.Create(ctx, member, credentials.CreateOpts{
		UserID: user, Type: "cert", Blob: "certificate",
	}).Extract()
	require.NoError(t, err)
	env.Alias(cert.ID, "cert-credential")
	env.Cleanup("credential "+cert.ID, func(ctx context.Context) error {
		return ignoreNotFound(credentials.Delete(ctx, admin, cert.ID).ExtractErr())
	})
	ec2, err := credentials.Create(ctx, member, credentials.CreateOpts{
		UserID: user, ProjectID: project, Type: "ec2", Blob: `{"access":"` + access + `","secret":"s"}`,
	}).Extract()
	require.NoError(t, err)
	env.Alias(ec2.ID, "ec2-credential")
	env.Cleanup("credential "+ec2.ID, func(ctx context.Context) error {
		return ignoreNotFound(credentials.Delete(ctx, admin, ec2.ID).ExtractErr())
	})
	assert.Equal(t, `{"access": "`+access+`", "secret": "s"}`, ec2.Blob)

	updated, err := credentials.Update(ctx, member, cert.ID, credentials.UpdateOpts{Blob: "rotated"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "rotated", updated.Blob)
	_, err = credentials.Update(ctx, member, cert.ID, credentials.UpdateOpts{Blob: "x", Type: "totp"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = credentials.Create(ctx, member, credentials.CreateOpts{UserID: user, Type: "ec2", Blob: "{}"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = credentials.Create(ctx, member, credentials.CreateOpts{
		UserID: user, ProjectID: project, Type: "ec2", Blob: "not json",
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = credentials.Create(ctx, member, credentials.CreateOpts{
		UserID: fixture.user(t, "other"), Type: "cert", Blob: "x",
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	pages, err := credentials.List(admin, credentials.ListOpts{UserID: user}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := credentials.ExtractCredentials(pages)
	require.NoError(t, err)
	assert.Len(t, listed, 2)
	issued, err := ec2credentials.Create(ctx, admin, user, ec2credentials.CreateOpts{TenantID: project}).Extract()
	require.NoError(t, err)
	env.Alias(issued.Access, "issued-access")
	env.Alias(issued.Secret, "issued-secret")
	pages, err = ec2credentials.List(member, user).AllPages(ctx)
	require.NoError(t, err)
	ec2Listed, err := ec2credentials.ExtractCredentials(pages)
	require.NoError(t, err)
	assert.Len(t, ec2Listed, 2)
	read, err := ec2credentials.Get(ctx, admin, user, access).Extract()
	require.NoError(t, err)
	assert.Equal(t, "s", read.Secret)
	require.NoError(t, ec2credentials.Delete(ctx, admin, user, issued.Access).ExtractErr())

	require.NoError(t, credentials.Delete(ctx, member, cert.ID).ExtractErr())
	_, err = credentials.Get(ctx, admin, cert.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func ignoreNotFound(err error) error {
	if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func identityAccessRules(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	ctx := env.Ctx()
	user, _, member := fixture.memberClient(t, "rules")
	secret := env.Name("secret")

	created, err := applicationcredentials.Create(ctx, member, user, applicationcredentials.CreateOpts{
		Name: env.Name("ruled"), Secret: secret, AccessRules: []applicationcredentials.AccessRule{
			{Service: "compute", Path: "/v2.1/servers", Method: "GET"},
		},
	}).Extract()
	require.NoError(t, err)
	env.Alias(created.ID, "ruled-credential")
	env.Cleanup("application credential "+created.ID, func(ctx context.Context) error {
		return ignoreNotFound(applicationcredentials.Delete(ctx, member, user, created.ID).ExtractErr())
	})
	require.Len(t, created.AccessRules, 1)
	ruleID := created.AccessRules[0].ID
	env.Alias(ruleID, "access-rule")

	reused, err := applicationcredentials.Create(ctx, member, user, applicationcredentials.CreateOpts{
		Name: env.Name("reused"), AccessRules: []applicationcredentials.AccessRule{{ID: ruleID}},
	}).Extract()
	require.NoError(t, err)
	env.Alias(reused.ID, "reused-credential")
	env.Alias(reused.Secret, "reused-secret")
	assert.Equal(t, created.AccessRules, reused.AccessRules)
	require.NoError(t, applicationcredentials.Delete(ctx, member, user, reused.ID).ExtractErr())

	pages, err := applicationcredentials.ListAccessRules(member, user).AllPages(ctx)
	require.NoError(t, err)
	rules, err := applicationcredentials.ExtractAccessRules(pages)
	require.NoError(t, err)
	assert.Equal(t, created.AccessRules, rules)
	rule, err := applicationcredentials.GetAccessRule(ctx, member, user, ruleID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "GET", rule.Method)
	err = applicationcredentials.DeleteAccessRule(ctx, member, user, ruleID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	result := tokens.Create(ctx, fixture.admin, &tokens.AuthOptions{
		ApplicationCredentialID: created.ID, ApplicationCredentialSecret: secret,
	})
	require.NoError(t, result.Err)
	ruledToken, err := result.ExtractTokenID()
	require.NoError(t, err)
	env.Alias(ruledToken, "ruled-token")
	err = tokens.Get(ctx, member, ruledToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	var inspected map[string]any
	_, err = member.Get(ctx, member.ServiceURL("auth", "tokens"), &inspected, &gophercloud.RequestOpts{
		MoreHeaders: map[string]string{"X-Subject-Token": ruledToken, "OpenStack-Identity-Access-Rules": "1.0"},
	})
	require.NoError(t, err)

	require.NoError(t, applicationcredentials.Delete(ctx, member, user, created.ID).ExtractErr())
	require.NoError(t, applicationcredentials.DeleteAccessRule(ctx, member, user, ruleID).ExtractErr())
	_, err = applicationcredentials.GetAccessRule(ctx, member, user, ruleID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
