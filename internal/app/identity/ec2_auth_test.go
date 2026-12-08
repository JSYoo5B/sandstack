package identity

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	memory "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ec2TestAccess = "AKIDEXAMPLE"
const ec2TestSecret = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"

type ec2AuthFixture struct {
	service     *Service
	resources   *memory.Resources
	credentials *memory.Credentials
	now         time.Time
	caller      domain.Token
}

func newEC2AuthFixture(t *testing.T) *ec2AuthFixture {
	t.Helper()
	f := &ec2AuthFixture{
		resources: memory.NewResources(), credentials: memory.NewCredentials(),
		now: time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC),
	}
	var err error
	f.service, err = New(Bootstrap{AdminPassword: "admin-password"}, time.Hour,
		func() time.Time { return f.now }, func() string { return "entropy" },
		f.resources, memory.New(), memory.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	f.service.WithCredentials(f.credentials, nil)
	f.caller, err = f.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: AdminUserID}, Password: "admin-password",
		Scope: domain.Scope{Project: domain.Selector{ID: AdminProjectID}},
	})
	require.NoError(t, err)
	require.True(t, f.credentials.Add(domain.CredentialRecord{
		ID: domain.EC2CredentialID(ec2TestAccess), UserID: AdminUserID, ProjectID: AdminProjectID, Type: "ec2",
		Blob: encodeBlob(blobObject{{key: "access", value: ec2TestAccess}, {key: "secret", value: ec2TestSecret}}),
	}))
	return f
}

// Signature v0's Action+Timestamp input is pinned python-keystoneclient behavior.
// https://github.com/openstack/python-keystoneclient/blob/6.0.0/keystoneclient/contrib/ec2/utils.py
func ec2SignedRequest(timestamp string) ec2sign.Object {
	signature := hmac.New(sha1.New, []byte(ec2TestSecret))
	_, _ = signature.Write([]byte("DescribeInstances" + timestamp))
	return ec2sign.Object{
		{Name: "access", Value: ec2TestAccess},
		{Name: "params", Value: ec2sign.Object{
			{Name: "SignatureVersion", Value: "0"}, {Name: "Action", Value: "DescribeInstances"},
			{Name: "Timestamp", Value: timestamp},
		}},
		{Name: "verb", Value: "GET"}, {Name: "host", Value: "example.com"}, {Name: "path", Value: "/"},
		{Name: "signature", Value: base64.StdEncoding.EncodeToString(signature.Sum(nil))},
	}
}

func (f *ec2AuthFixture) exchange(request ec2sign.Object) (domain.Token, error) {
	return f.service.AuthenticateEC2(f.caller.ID, func() (ec2sign.Object, error) { return request, nil })
}

func TestEC2DirectExchangeBypassesMFAAndDoesNotBindPlainCredential(t *testing.T) {
	f := newEC2AuthFixture(t)
	user, found := f.resources.GetUser(AdminUserID)
	require.True(t, found)
	user.Options = domain.Attributes{multiFactorAuthRulesOption: [][]string{{"password", "token"}}}
	require.True(t, f.resources.UpdateUser(user))
	request := ec2SignedRequest(f.now.Format(time.RFC3339))
	signature, _ := ec2Field(request, "signature")
	assert.Equal(t, "jqWQiIKd6C/8oxoMANkRM1cbySo=", signature,
		"independent pinned python-keystoneclient oracle vector")

	issued, err := f.exchange(request)

	require.NoError(t, err)
	assert.Equal(t, []string{"ec2credential"}, issued.Methods)
	assert.Equal(t, AdminUserID, issued.User.ID)
	require.NotNil(t, issued.Project)
	assert.Equal(t, AdminProjectID, issued.Project.ID)
	assert.Equal(t, f.now.Add(time.Hour), issued.ExpiresAt)
	assert.NotEmpty(t, issued.Roles)
	assert.Nil(t, issued.ApplicationCredential)
	assert.Nil(t, issued.OAuth1)
	assert.Nil(t, issued.Trust)
	require.True(t, f.credentials.Remove(domain.EC2CredentialID(ec2TestAccess)))
	assert.NoError(t, f.service.Validate(issued.ID), "plain credential deletion is not token revocation")
	_, err = f.service.AuthenticateToken(domain.TokenAuth{ID: issued.ID})
	assert.ErrorIs(t, err, ErrDelegatedToken)
}

func TestEC2PolicyPrecedesBodyAndProofPrecedesResourceLookup(t *testing.T) {
	f := newEC2AuthFixture(t)
	read := false
	_, err := f.service.AuthenticateEC2("missing", func() (ec2sign.Object, error) { read = true; return nil, errors.New("body") })
	assert.ErrorIs(t, err, ErrInvalidToken)
	assert.False(t, read)
	require.True(t, f.resources.CreateUser(domain.UserRecord{
		ID: "member", Name: "member", DomainID: DefaultDomainID, Enabled: true,
		Passwords: []domain.Password{newPassword("member", "password", f.now, false)},
	}))
	require.True(t, f.resources.AddAssignment(domain.Assignment{
		RoleID: MemberRoleID, ActorKind: domain.ActorUser, ActorID: "member",
		TargetKind: domain.TargetProject, TargetID: AdminProjectID,
	}))
	member, err := f.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: "member"}, Password: "password",
		Scope: domain.Scope{Project: domain.Selector{ID: AdminProjectID}},
	})
	require.NoError(t, err)
	_, err = f.service.AuthenticateEC2(member.ID, func() (ec2sign.Object, error) {
		read = true
		return nil, errors.New("body")
	})
	assert.ErrorIs(t, err, ErrForbidden)
	assert.False(t, read)

	bad := ec2SignedRequest(f.now.Format(time.RFC3339))
	for i := range bad {
		if bad[i].Name == "signature" {
			bad[i].Value = "bad"
		}
	}
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.ProjectID = "missing-project"
	require.True(t, f.credentials.Update(record))
	_, err = f.exchange(bad)
	assert.EqualError(t, err, ec2UnauthorizedMessage)
	_, err = f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
	assert.EqualError(t, err, "Could not find project: missing-project.")
}

func TestEC2TimestampWindowIsInclusiveAndAllowsFutureSignedRequests(t *testing.T) {
	cases := []struct {
		name      string
		timestamp string
		allowed   bool
	}{
		{name: "exact expiry", timestamp: "2015-08-30T12:21:00Z", allowed: true},
		{name: "expired", timestamp: "2015-08-30T12:20:59Z"},
		{name: "future", timestamp: "2015-08-31T12:36:00Z", allowed: true},
		{name: "basic", timestamp: "20150830T123600Z", allowed: true},
		{name: "HTTP date", timestamp: "Sun, 30 Aug 2015 12:36:00 GMT", allowed: true},
		{name: "epoch", timestamp: "1440938160", allowed: true},
		{name: "invalid", timestamp: "not-a-date"},
		{name: "missing", timestamp: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEC2AuthFixture(t)
			issued, err := f.exchange(ec2SignedRequest(tc.timestamp))
			if tc.allowed {
				require.NoError(t, err)
				assert.NotEmpty(t, issued.ID)
			} else {
				assert.EqualError(t, err, ec2UnauthorizedMessage)
				assert.Empty(t, issued.ID)
			}
		})
	}
}

func TestEC2UnknownAccessTypeAndDisabledOwnerUseNativeErrorClasses(t *testing.T) {
	f := newEC2AuthFixture(t)
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Type = "not-ec2"
	require.True(t, f.credentials.Update(record))
	_, err := f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
	assert.ErrorIs(t, err, ErrEC2AccessKeyNotFound)
	record.Type = "ec2"
	require.True(t, f.credentials.Update(record))
	require.True(t, f.resources.CreateUser(domain.UserRecord{ID: "disabled", Name: "disabled", DomainID: DefaultDomainID}))
	record.UserID = "disabled"
	require.True(t, f.credentials.Update(record))
	_, err = f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
	assert.EqualError(t, err, ec2UnauthorizedMessage)
}

func TestEC2ApplicationCredentialBindingKeepsAttenuationExpiryAndRevocation(t *testing.T) {
	f := newEC2AuthFixture(t)
	expires := f.now.Add(5 * time.Minute)
	credential := domain.ApplicationCredential{
		ID: "bound-app", UserID: AdminUserID, ProjectID: AdminProjectID, Name: "bound",
		Roles: []domain.Role{{ID: ReaderRoleID, Name: "reader"}}, ExpiresAt: &expires,
		AccessRules: []domain.AccessRule{{Service: "image", Path: "/images", Method: "GET"}},
	}
	require.True(t, f.service.credentials.Add(credential))
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Blob = encodeBlob(blobObject{
		{key: "access", value: ec2TestAccess}, {key: "secret", value: ec2TestSecret},
		{key: "app_cred_id", value: credential.ID},
		{key: "access_token_id", value: "ignored-oauth-binding"},
	})
	require.True(t, f.credentials.Update(record))

	issued, err := f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))

	require.NoError(t, err)
	assert.Equal(t, expires, issued.ExpiresAt)
	assert.Equal(t, credential.Roles, issued.Roles)
	require.NotNil(t, issued.ApplicationCredential)
	assert.Equal(t, credential.AccessRules, issued.ApplicationCredential.AccessRules)
	assert.Equal(t, []string{"ec2credential"}, issued.Methods)
	require.True(t, f.service.credentials.Remove(credential.ID))
	assert.ErrorIs(t, f.service.Validate(issued.ID), ErrInvalidToken)
}

func TestEC2OAuthBindingRetainsAccessRowWithoutCappingToAccessExpiry(t *testing.T) {
	f := newEC2AuthFixture(t)
	access := domain.OAuth1AccessToken{
		ID: "bound-oauth", ConsumerID: "consumer", UserID: AdminUserID, ProjectID: AdminProjectID,
		RoleIDs: []string{ReaderRoleID}, ExpiresAt: f.now.Add(-time.Minute),
	}
	require.True(t, f.resources.CreateConsumer(domain.Consumer{ID: access.ConsumerID, Secret: "secret"}))
	// SQL creates the access row and consumes a request atomically; use that real
	// repository operation instead of introducing an alternate access-token store.
	require.True(t, f.resources.CreateOAuth1RequestToken(domain.OAuth1RequestToken{
		ID: "request", ConsumerID: access.ConsumerID, UserID: access.UserID,
		ProjectID: access.ProjectID, RoleIDs: access.RoleIDs,
	}))
	_, exchanged := f.resources.ExchangeOAuth1RequestToken("request", access)
	require.True(t, exchanged)
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Blob = encodeBlob(blobObject{
		{key: "access", value: ec2TestAccess}, {key: "secret", value: ec2TestSecret},
		{key: "access_token_id", value: access.ID},
	})
	require.True(t, f.credentials.Update(record))

	issued, err := f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))

	require.NoError(t, err)
	assert.Equal(t, f.now.Add(time.Hour), issued.ExpiresAt)
	require.NotNil(t, issued.OAuth1)
	assert.Equal(t, access.ID, issued.OAuth1.AccessTokenID)
	assert.Equal(t, []domain.Role{{ID: ReaderRoleID, Name: "reader"}}, issued.Roles)
	require.True(t, f.resources.DeleteOAuth1AccessToken(access.ID))
	assert.ErrorIs(t, f.service.Validate(issued.ID), ErrInvalidToken)
}

func TestEC2TrustBindingPreservesCredentialProjectAndDoesNotConsumeUses(t *testing.T) {
	f := newEC2AuthFixture(t)
	require.True(t, f.resources.CreateUser(domain.UserRecord{
		ID: "trustee", Name: "trustee", DomainID: DefaultDomainID, Enabled: true,
	}))
	require.True(t, f.resources.CreateDomain(domain.DomainRecord{
		ID: "trust-domain", Name: "trust-domain", Enabled: true,
	}))
	require.True(t, f.resources.CreateProject(domain.ProjectRecord{
		ID: "trust-project", Name: "trust-project", DomainID: "trust-domain",
		ParentID: "trust-domain", Enabled: true,
	}))
	require.True(t, f.resources.AddAssignment(domain.Assignment{
		RoleID: ReaderRoleID, ActorKind: domain.ActorUser, ActorID: AdminUserID,
		TargetKind: domain.TargetProject, TargetID: "trust-project",
	}))
	uses := 1
	trust := domain.TrustRecord{
		ID: "bound-trust", TrustorUserID: AdminUserID, TrusteeUserID: "trustee",
		ProjectID: "trust-project", Impersonation: true, RoleIDs: []string{ReaderRoleID}, RemainingUses: &uses,
	}
	require.True(t, f.resources.CreateTrust(trust))
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Blob = encodeBlob(blobObject{
		{key: "access", value: ec2TestAccess}, {key: "secret", value: ec2TestSecret}, {key: "trust_id", value: trust.ID},
	})
	require.True(t, f.credentials.Update(record))
	bad := ec2SignedRequest(f.now.Format(time.RFC3339))
	for i := range bad {
		if bad[i].Name == "signature" {
			bad[i].Value = "invalid"
		}
	}
	_, err := f.exchange(bad)
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	unchanged, found := f.resources.GetTrust(trust.ID)
	require.True(t, found)
	require.NotNil(t, unchanged.RemainingUses)
	assert.Equal(t, 1, *unchanged.RemainingUses)

	issued, err := f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))

	require.NoError(t, err)
	assert.Equal(t, AdminUserID, issued.User.ID)
	require.NotNil(t, issued.Trust)
	assert.Equal(t, "trustee", issued.Trust.TrusteeUserID)
	stored, found := f.resources.GetTrust(trust.ID)
	require.True(t, found)
	require.NotNil(t, stored.RemainingUses)
	assert.Equal(t, 1, *stored.RemainingUses)
	require.NotNil(t, issued.Project)
	assert.Equal(t, AdminProjectID, issued.Project.ID)
	assert.Equal(t, DefaultDomainID, issued.Project.Domain.ID)
	require.NotNil(t, issued.TrustProject)
	assert.Equal(t, "trust-project", issued.TrustProject.ID)
	assert.Equal(t, "trust-project", issued.TrustProject.Name)
	raw, found := f.service.store.Lookup(issued.ID, f.now, 0)
	require.True(t, found)
	assert.Equal(t, AdminProjectID, raw.ProjectID)
	second, err := f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
	require.NoError(t, err)
	assert.NotEqual(t, issued.ID, second.ID)
	assert.Equal(t, AdminProjectID, second.Project.ID)
}
