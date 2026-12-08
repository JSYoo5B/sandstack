package identity

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func s3LegacyRequest(token []byte, secret string) ec2sign.Object {
	signature := hmac.New(sha1.New, []byte(secret))
	_, _ = signature.Write(token)
	return ec2sign.Object{
		{Name: "access", Value: ec2TestAccess}, {Name: "token", Value: base64.URLEncoding.EncodeToString(token)},
		{Name: "signature", Value: base64.StdEncoding.EncodeToString(signature.Sum(nil))},
	}
}

func s3V4Request(timestamp, service string) ec2sign.Object {
	date := timestamp[:8]
	text := "AWS4-HMAC-SHA256\n" + timestamp + "\n" + date + "/test-region/" + service + "/aws4_request\n" + strings.Repeat("0", 64)
	sign := func(key []byte, value string) []byte {
		hash := hmac.New(sha256.New, key)
		_, _ = hash.Write([]byte(value))
		return hash.Sum(nil)
	}
	key := []byte("AWS4" + ec2TestSecret)
	for _, part := range []string{date, "test-region", service, "aws4_request"} {
		key = sign(key, part)
	}
	return ec2sign.Object{
		{Name: "access", Value: ec2TestAccess}, {Name: "token", Value: base64.URLEncoding.EncodeToString([]byte(text))},
		{Name: "signature", Value: hex.EncodeToString(sign(key, text))},
	}
}

func (f *ec2AuthFixture) s3Exchange(request ec2sign.Object) (domain.Token, error) {
	return f.service.AuthenticateS3(f.caller.ID, func() (ec2sign.Object, error) { return request, nil })
}

// Keystone uses the date extracted from the verified S3 string-to-sign when
// no explicit Timestamp/X-Amz-Date operand was supplied.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/s3tokens.py#L103-L155
func TestS3DirectExchangeExtractsSignedTimestampLayouts(t *testing.T) {
	tests := []struct {
		name    string
		request ec2sign.Object
	}{
		{name: "V2 HTTP date", request: s3LegacyRequest([]byte("GET\n\n\nSun, 30 Aug 2015 12:36:00 GMT\n/bucket/key"), ec2TestSecret)},
		{name: "V2 query expiry", request: s3LegacyRequest([]byte("GET\n\n\n1440938160\n/bucket/key"), ec2TestSecret)},
		{name: "V2 amz date", request: s3LegacyRequest([]byte("GET\n\n\n\nX-AmZ-DaTe: 20150830T123600Z\n/bucket/key"), ec2TestSecret)},
		{name: "V4 s3", request: s3V4Request("20150830T123600Z", "s3")},
		{name: "V4 iam", request: s3V4Request("20150830T123600Z", "iam")},
		{name: "V4 sts", request: s3V4Request("20150830T123600Z", "sts")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newEC2AuthFixture(t)
			user, found := f.resources.GetUser(AdminUserID)
			require.True(t, found)
			user.Options = domain.Attributes{multiFactorAuthRulesOption: [][]string{{"password", "token"}}}
			require.True(t, f.resources.UpdateUser(user))

			issued, err := f.s3Exchange(test.request)

			require.NoError(t, err)
			assert.Equal(t, []string{"ec2credential"}, issued.Methods)
			assert.Equal(t, AdminUserID, issued.User.ID)
			require.NotNil(t, issued.Project)
			assert.Equal(t, AdminProjectID, issued.Project.ID)
			assert.Equal(t, f.now.Add(time.Hour), issued.ExpiresAt)
			assert.NotEmpty(t, issued.Roles)
		})
	}
}

func TestS3TimestampExplicitPrecedenceAndExpiryBoundary(t *testing.T) {
	for _, test := range []struct {
		name, timestamp string
		allowed         bool
	}{
		{"exact boundary", "20150830T122100Z", true}, {"expired", "20150830T122059Z", false},
		{"future", "20150831T123600Z", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newEC2AuthFixture(t)
			token, err := f.s3Exchange(s3V4Request(test.timestamp, "s3"))
			if test.allowed {
				require.NoError(t, err)
				assert.NotEmpty(t, token.ID)
			} else {
				assert.ErrorIs(t, err, ErrInvalidCredentials)
			}
		})
	}
	f := newEC2AuthFixture(t)
	old := s3V4Request("20140830T123600Z", "s3")
	old = append(old, ec2sign.Field{Name: "params", Value: ec2sign.Object{
		{Name: "Timestamp", Value: f.now.Format(time.RFC3339)},
		{Name: "X-Amz-Date", Value: "invalid-lower-priority"},
	}}, ec2sign.Field{Name: "headers", Value: ec2sign.Object{{Name: "X-Amz-Date", Value: "invalid-lower-priority"}}})
	_, err := f.s3Exchange(old)
	require.NoError(t, err, "source gives explicit Timestamp precedence even over an old signed token")
	old = append(old, ec2sign.Field{Name: "params", Value: ec2sign.Object{}},
		ec2sign.Field{Name: "headers", Value: ec2sign.Object{{Name: "X-Amz-Date", Value: f.now.Format(time.RFC3339)}}})
	_, err = f.s3Exchange(old)
	require.NoError(t, err)
	old = append(old, ec2sign.Field{Name: "headers", Value: ec2sign.Object{}},
		ec2sign.Field{Name: "params", Value: ec2sign.Object{{Name: "X-Amz-Date", Value: f.now.Format(time.RFC3339)}}})
	_, err = f.s3Exchange(old)
	require.NoError(t, err)
}

func TestS3SignatureErrorsPrecedeResourcesButTimestampErrorsFollowResources(t *testing.T) {
	f := newEC2AuthFixture(t)
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.ProjectID = "missing-project"
	require.True(t, f.credentials.Update(record))
	bad := s3V4Request("20140830T123600Z", "s3")
	bad = append(bad, ec2sign.Field{Name: "signature", Value: "bad"})
	_, err := f.s3Exchange(bad)
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	malformed := append(bad, ec2sign.Field{Name: "token", Value: "a"})
	_, err = f.s3Exchange(malformed)
	assert.ErrorIs(t, err, ErrUnexpected, "binascii.Error has no registered TypeError400 handler")
	_, err = f.s3Exchange(s3V4Request("20140830T123600Z", "s3"))
	assert.EqualError(t, err, "Could not find project: missing-project.")
}

func TestS3SignedBytesWithoutTimestampRequireExplicitOverride(t *testing.T) {
	f := newEC2AuthFixture(t)
	for _, token := range [][]byte{[]byte("no timestamp"), {'G', 'E', 'T', '\n', 0xff}} {
		request := s3LegacyRequest(token, ec2TestSecret)
		_, err := f.s3Exchange(request)
		assert.ErrorIs(t, err, ErrInvalidCredentials)
		request = append(request, ec2sign.Field{Name: "params", Value: ec2sign.Object{
			{Name: "Timestamp", Value: f.now.Format(time.RFC3339)},
		}})
		_, err = f.s3Exchange(request)
		require.NoError(t, err)
	}
}

func TestS3LegacySecretConversionDiffersFromEC2AndV4(t *testing.T) {
	f := newEC2AuthFixture(t)
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Blob = encodeBlob(blobObject{{key: "access", value: ec2TestAccess}, {key: "secret", value: nil}})
	require.True(t, f.credentials.Update(record))
	request := s3LegacyRequest([]byte("GET\n\n\nSun, 30 Aug 2015 12:36:00 GMT\n/bucket/key"), "None")
	_, err := f.s3Exchange(request)
	require.NoError(t, err, "S3 legacy HMAC key uses Python str(secret)")
	_, err = f.s3Exchange(s3V4Request("20150830T123600Z", "s3"))
	assert.ErrorIs(t, err, ErrValidation, "valid V4 scope reaches nonstring secret TypeError")
	_, err = f.s3Exchange(s3V4Request("20150830T123600Z", "ec2"))
	assert.ErrorIs(t, err, ErrInvalidCredentials, "invalid V4 service fails before secret type checking")
	_, err = f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
	assert.ErrorIs(t, err, ErrUnexpected, "EC2 requires the stored secret's encode method")
}

func TestS3DirectExchangeRetainsApplicationCredentialRestrictions(t *testing.T) {
	f := newEC2AuthFixture(t)
	expires := f.now.Add(3 * time.Minute)
	credential := domain.ApplicationCredential{
		ID: "s3-backing", Name: "s3-backing", UserID: AdminUserID, ProjectID: AdminProjectID,
		Roles: []domain.Role{{ID: ReaderRoleID, Name: "reader"}}, ExpiresAt: &expires,
		AccessRules: []domain.AccessRule{{Service: "object-store", Method: "GET", Path: "/bucket/*"}},
	}
	require.True(t, f.service.credentials.Add(credential))
	record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
	require.True(t, found)
	record.Blob = encodeBlob(blobObject{
		{key: "access", value: ec2TestAccess}, {key: "secret", value: ec2TestSecret},
		{key: "app_cred_id", value: credential.ID},
	})
	require.True(t, f.credentials.Update(record))

	issued, err := f.s3Exchange(s3V4Request("20150830T123600Z", "s3"))

	require.NoError(t, err)
	assert.Equal(t, expires, issued.ExpiresAt)
	assert.Equal(t, credential.Roles, issued.Roles)
	require.NotNil(t, issued.ApplicationCredential)
	assert.Equal(t, credential.AccessRules, issued.ApplicationCredential.AccessRules)
	require.True(t, f.credentials.Remove(record.ID))
	assert.NoError(t, f.service.Validate(issued.ID), "deleting plain EC2 proof does not revoke the token")
	require.True(t, f.service.credentials.Remove(credential.ID))
	assert.ErrorIs(t, f.service.Validate(issued.ID), ErrInvalidToken)
}

func TestS3LegacyStringifiesNestedStoredSecretWithPythonRepresentations(t *testing.T) {
	tests := []struct{ name, secretJSON, pythonSecret string }{
		{
			name: "object", secretJSON: `{"label":true,"nested":[1,{"k":"v"}]}`,
			pythonSecret: "{'label': True, 'nested': [1, {'k': 'v'}]}",
		},
		{
			name: "array", secretJSON: `[{"flag":false},null,["x",{"n":2}]]`,
			pythonSecret: "[{'flag': False}, None, ['x', {'n': 2}]]",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newEC2AuthFixture(t)
			record, found := f.credentials.Get(domain.EC2CredentialID(ec2TestAccess))
			require.True(t, found)
			record.Blob = `{"access":"` + ec2TestAccess + `","secret":` + test.secretJSON + `}`
			require.True(t, f.credentials.Update(record))
			request := s3LegacyRequest([]byte("GET\n\n\nSun, 30 Aug 2015 12:36:00 GMT\n/bucket/key"), test.pythonSecret)

			token, err := f.s3Exchange(request)

			require.NoError(t, err)
			assert.Equal(t, AdminUserID, token.User.ID)
			_, err = f.exchange(ec2SignedRequest(f.now.Format(time.RFC3339)))
			assert.ErrorIs(t, err, ErrUnexpected, "EC2 keeps its string-only secret behavior")
		})
	}
}
