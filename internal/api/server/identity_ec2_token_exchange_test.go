package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ec2TokenExchangePath = identityPath + "/ec2tokens"

type ec2ExchangeFixture struct {
	instance        *httptest.Server
	owner           *gophercloud.ProviderClient
	identity, admin *gophercloud.ServiceClient
	credential      *ec2credentials.Credential
}

func newEC2ExchangeFixture(t *testing.T) ec2ExchangeFixture {
	t.Helper()
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	identity := identityClient(t, owner, instance.URL)
	credential, err := ec2credentials.Create(t.Context(), identity, tokenUserID(t, owner), ec2credentials.CreateOpts{
		TenantID: tokenProjectID(t, owner),
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, tokenUserID(t, owner), credential.UserID)
	assert.Equal(t, tokenProjectID(t, owner), credential.TenantID)
	require.NotEmpty(t, credential.Access)
	require.NotEmpty(t, credential.Secret)
	return ec2ExchangeFixture{
		instance: instance, owner: owner, identity: identity,
		admin: domainAdminClient(t, instance, false), credential: credential,
	}
}

func ec2ExchangeOptions(credential *ec2credentials.Credential, version string, date time.Time) *ec2tokens.AuthOptions {
	opts := &ec2tokens.AuthOptions{
		Access: credential.Access, Secret: credential.Secret,
		Host: "ec2.example.test", Path: "/", Verb: "GET",
	}
	if version == "2" {
		opts.Params = map[string]string{
			"Action": "DescribeInstances", "SignatureVersion": "2",
			"SignatureMethod": ec2tokens.EC2CredentialsHmacSha256V2,
			"Timestamp":       date.UTC().Format(time.RFC3339),
		}
	} else {
		hash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		opts.Params = map[string]string{}
		opts.Headers = map[string]string{
			"Host":                opts.Host,
			"X-Amz-Date":          date.UTC().Format(ec2tokens.EC2CredentialsTimestampFormatV4),
			"X-Amz-SignedHeaders": "host;x-amz-date",
		}
		opts.Timestamp = &date
		opts.BodyHash = &hash
		opts.Region, opts.Service = "us-east-1", "ec2"
	}
	return opts
}

func ec2SignedCredentials(t *testing.T, opts *ec2tokens.AuthOptions) map[string]any {
	t.Helper()
	body, err := opts.ToTokenV3CreateMap(nil)
	require.NoError(t, err)
	delete(body["credentials"].(map[string]any), "token")
	// Normalize through the actual wire encoding (V2 signatures are SDK []byte).
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	var decoded struct {
		Credentials map[string]any `json:"credentials"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return decoded.Credentials
}

func ec2JSON(t *testing.T, body map[string]any) string {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	return string(data)
}

func assertEC2ExchangeError(t *testing.T, status int, body []byte, want int, message string) {
	t.Helper()
	require.Equal(t, want, status, "%s", body)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": want, "title": http.StatusText(want), "message": message,
	}), string(body))
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 api/ec2tokens.py and
// api/_shared/EC2_S3_Resource.py; signatures are produced by Gophercloud2.15.0.
func TestGophercloudExchangesEC2SignaturesForIdentityTokens(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	ownerResult, ok := f.owner.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	expectedRoles, err := ownerResult.ExtractRoles()
	require.NoError(t, err)
	expectedCatalog, err := ownerResult.ExtractServiceCatalog()
	require.NoError(t, err)
	serviceUser, err := users.Create(t.Context(), f.admin, users.CreateOpts{
		Name: "ec2-service-caller", DomainID: "default", Password: grantUserPassword,
	}).Extract()
	require.NoError(t, err)
	rolePages, err := roles.List(f.admin, roles.ListOpts{Name: "service"}).AllPages(t.Context())
	require.NoError(t, err)
	serviceRoles, err := roles.ExtractRoles(rolePages)
	require.NoError(t, err)
	require.Len(t, serviceRoles, 1)
	require.NoError(t, roles.Assign(t.Context(), f.admin, serviceRoles[0].ID, roles.AssignOpts{
		UserID: serviceUser.ID, ProjectID: bootstrapProjectID,
	}).ExtractErr())
	serviceProvider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: f.instance.URL + identityPath,
		UserID:           serviceUser.ID, Password: grantUserPassword,
		Scope: &gophercloud.AuthScope{ProjectID: bootstrapProjectID},
	})
	require.NoError(t, err)
	serviceCaller := identityClient(t, serviceProvider, f.instance.URL)
	var issuedID string
	for _, test := range []struct {
		version string
		caller  *gophercloud.ServiceClient
	}{{"2", f.admin}, {"4", serviceCaller}} {
		result := ec2tokens.Create(t.Context(), test.caller, ec2ExchangeOptions(f.credential, test.version, time.Now().UTC()))
		issued, err := result.ExtractToken()
		require.NoError(t, err, "signatureV%s", test.version)
		assert.Equal(t, issued.ID, result.Header.Get("X-Subject-Token"))
		require.NotEmpty(t, issued.ID)
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, f.credential.TenantID, project.ID)
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, f.credential.UserID, user.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		assert.ElementsMatch(t, expectedRoles, actualRoles)
		catalog, err := result.ExtractServiceCatalog()
		require.NoError(t, err)
		assert.Equal(t, expectedCatalog, catalog)
		var response struct {
			Token map[string]any `json:"token"`
		}
		require.NoError(t, result.Result.ExtractInto(&response))
		assert.Equal(t, []any{"ec2credential"}, response.Token["methods"])
		assert.NotContains(t, response.Token, "application_credential")
		assert.NotContains(t, response.Token, "OS-OAUTH1")
		issuedID = issued.ID
	}
	compute, err := openstack.NewComputeV2(f.owner, gophercloud.EndpointOpts{})
	require.NoError(t, err)
	baselinePages, err := servers.ListSimple(compute, nil).AllPages(t.Context())
	require.NoError(t, err)
	baselineServers, err := servers.ExtractServers(baselinePages)
	require.NoError(t, err)
	delegatedCompute := *compute
	delegatedCompute.ProviderClient = &gophercloud.ProviderClient{TokenID: issuedID}
	actualPages, err := servers.ListSimple(&delegatedCompute, nil).AllPages(t.Context())
	require.NoError(t, err)
	actualServers, err := servers.ExtractServers(actualPages)
	require.NoError(t, err)
	assert.Equal(t, baselineServers, actualServers)
	status, _, body := request(t, f.instance, http.MethodPost, tokensPath,
		fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},`+
			`"scope":{"project":{"id":%q}}}}`, issuedID, f.credential.TenantID), nil)
	assertEC2ExchangeError(t, status, body, http.StatusForbidden,
		"You are not authorized to perform the requested action: "+
			"Using a delegated token to create another token is not allowed..")
	credentialPath := "/users/" + f.credential.UserID + "/credentials/OS-EC2/" + f.credential.Access
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, credentialPath},
		{http.MethodDelete, credentialPath},
		{http.MethodGet, "/users/" + f.credential.UserID},
		{http.MethodGet, "/auth/catalog"},
	} {
		status, body := keystoneRequest(t, f.instance, issuedID, call.method, call.path, "")
		assertEC2ExchangeError(t, status, body, http.StatusForbidden,
			"You are not authorized to perform the requested action.")
	}
	custom, err := roles.Create(t.Context(), f.admin, roles.CreateOpts{Name: "ec2-live-role"}).Extract()
	require.NoError(t, err)
	require.NoError(t, roles.Assign(t.Context(), f.admin, custom.ID, roles.AssignOpts{
		UserID: f.credential.UserID, ProjectID: f.credential.TenantID,
	}).ExtractErr())
	_, err = users.Update(t.Context(), f.admin, f.credential.UserID, users.UpdateOpts{Options: map[users.Option]any{
		users.MultiFactorAuthEnabled: true, users.MultiFactorAuthRules: [][]string{{"password", "token"}},
	}}).Extract()
	require.NoError(t, err)
	passwordBody := fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],`+
		`"password":{"user":{"id":%q,"password":%q}}},"scope":{"project":{"id":%q}}}}`,
		f.credential.UserID, password, f.credential.TenantID)
	status, headers, body := request(t, f.instance, http.MethodPost, tokensPath, passwordBody, nil)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	require.NotEmpty(t, headers.Get(mfaReceiptHeader))
	result := ec2tokens.Create(t.Context(), f.admin, ec2ExchangeOptions(f.credential, "2", time.Now().UTC()))
	fresh, err := result.ExtractToken()
	require.NoError(t, err)
	liveRoles, err := result.ExtractRoles()
	require.NoError(t, err)
	assert.ElementsMatch(t, append(expectedRoles, tokens.Role{ID: custom.ID, Name: custom.Name}), liveRoles)
	beforeDelete := tokens.Get(t.Context(), f.admin, fresh.ID)
	require.NoError(t, beforeDelete.Err)
	require.NoError(t, ec2credentials.Delete(t.Context(), f.admin, f.credential.UserID, f.credential.Access).ExtractErr())
	afterDelete := tokens.Get(t.Context(), f.admin, fresh.ID)
	require.NoError(t, afterDelete.Err)
	assert.Equal(t, beforeDelete.Body, afterDelete.Body)
	proof := ec2SignedCredentials(t, ec2ExchangeOptions(f.credential, "2", time.Now().UTC()))
	status, body = keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens",
		ec2JSON(t, map[string]any{"credentials": proof}))
	assertEC2ExchangeError(t, status, body, http.StatusNotFound, "EC2 access key not found.")
}

func TestIdentityEC2ExchangePolicyJSONAndRouting(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	proof := ec2SignedCredentials(t, ec2ExchangeOptions(f.credential, "2", time.Now().UTC()))
	signed := ec2JSON(t, map[string]any{"credentials": proof})
	for _, payload := range []string{signed, "{}", `{"credentials":"invalid-wrapper"}`} {
		status, body := keystoneRequest(t, f.instance, f.owner.Token(), http.MethodPost, "/ec2tokens", payload)
		require.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:ec2tokens_validate"), string(body))
		status, body = keystoneRequest(t, f.instance, "", http.MethodPost, "/ec2tokens", payload)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	for _, payload := range []string{"", "{}"} {
		status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens", payload)
		assertEC2ExchangeError(t, status, body, http.StatusBadRequest, "request must include a request body")
	}
	for _, test := range []struct{ body, contentType string }{
		{"{", "application/json"}, {"[]", "application/json"}, {"null", "application/json"}, {"true", "application/json"},
		{signed, "text/plain"},
		{signed, "text/vnd.test+json"},
		{"{\"note\":\"" + string([]byte{0xff}) + "\"}", "application/json"},
	} {
		for _, token := range []string{f.admin.TokenID, f.owner.Token(), ""} {
			for _, method := range []string{http.MethodPost, http.MethodPut} {
				status, _, body := request(t, f.instance, method, ec2TokenExchangePath, test.body,
					map[string]string{"X-Auth-Token": token, "Content-Type": test.contentType})
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
		}
	}
	status, _, body := request(t, f.instance, http.MethodPost, ec2TokenExchangePath, signed,
		map[string]string{"X-Auth-Token": f.admin.TokenID, "Content-Type": "application/vnd.test+json"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	allow := func(value string) []string {
		result := strings.Split(value, ",")
		for index := range result {
			result[index] = strings.TrimSpace(result[index])
		}
		return result
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		status, headers, body := request(t, f.instance, method, ec2TokenExchangePath, "", nil)
		require.Equal(t, http.StatusMethodNotAllowed, status, "%s", body)
		if method == http.MethodGet || method == http.MethodHead {
			assert.ElementsMatch(t, []string{"POST"}, allow(headers.Get("Allow")))
		} else {
			assert.ElementsMatch(t, []string{"GET", "HEAD", "POST", "OPTIONS"}, allow(headers.Get("Allow")))
		}
		if method == http.MethodHead {
			assert.Empty(t, body)
		} else {
			assert.JSONEq(t, `{"message":"The method is not allowed for the requested URL."}`, string(body))
		}
	}
	status, headers, body := request(t, f.instance, http.MethodOptions, ec2TokenExchangePath, "", nil)
	assert.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)
	assert.True(t, strings.HasPrefix(headers.Get("Content-Type"), "text/html"))
	assert.ElementsMatch(t, []string{"GET", "HEAD", "POST", "OPTIONS"}, allow(headers.Get("Allow")))
}

func TestIdentityEC2ExchangeLegacyWrappersSignaturesAndTimestamps(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	valid := func() map[string]any {
		return ec2SignedCredentials(t, ec2ExchangeOptions(f.credential, "2", time.Now().UTC()))
	}
	for _, body := range []map[string]any{
		{"credential": valid()}, {"ec2Credentials": valid()},
		{"credentials": map[string]any{}, "credential": valid()},
		{"credentials": []any{}, "credential": valid(), "ec2Credentials": map[string]any{"access": "unknown"}},
	} {
		status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens", ec2JSON(t, body))
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	priority := map[string]any{"credentials": map[string]any{"access": "unknown"}, "credential": valid()}
	status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens", ec2JSON(t, priority))
	assertEC2ExchangeError(t, status, body, http.StatusNotFound, "EC2 access key not found.")
	for _, test := range []struct {
		name   string
		mutate func(map[string]any)
		status int
	}{
		{"bad signature", func(p map[string]any) { p["signature"] = "wrong" }, 401},
		{"missing signature", func(p map[string]any) { delete(p, "signature") }, 401},
		{"unknown version", func(p map[string]any) { p["params"].(map[string]any)["SignatureVersion"] = "unknown" }, 500},
		{"missing signer params", func(p map[string]any) { delete(p, "params") }, 500},
		{"missing signer path", func(p map[string]any) { delete(p, "path") }, 500},
		{"boolean signature", func(p map[string]any) { p["signature"] = true }, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			proof := valid()
			test.mutate(proof)
			status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens",
				ec2JSON(t, map[string]any{"credentials": proof}))
			require.Equal(t, test.status, status, "%s", body)
			if test.status == 401 {
				assertEC2ExchangeError(t, status, body, 401, "The request you have made requires authentication.")
			}
		})
	}
	for _, test := range []struct {
		name      string
		date      time.Time
		timestamp bool
		status    int
	}{
		{"missing timestamp", time.Now().UTC(), false, 401},
		{"stale timestamp", time.Now().UTC().Add(-16 * time.Minute), true, 401},
		{"future timestamp", time.Now().UTC().Add(time.Hour), true, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			opts := ec2ExchangeOptions(f.credential, "2", test.date)
			if !test.timestamp {
				delete(opts.Params, "Timestamp")
			}
			proof := ec2SignedCredentials(t, opts)
			proof["token"] = "unsigned-cannot-bypass-timestamp"
			status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens",
				ec2JSON(t, map[string]any{"credentials": proof}))
			require.Equal(t, test.status, status, "%s", body)
			if test.status == 401 {
				assertEC2ExchangeError(t, status, body, 401, "The request you have made requires authentication.")
			}
		})
	}
	retry := valid()
	retry["host"] = "ec2.example.test:8773"
	status, body = keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/ec2tokens",
		ec2JSON(t, map[string]any{"credentials": retry}))
	require.Equal(t, http.StatusOK, status, "%s", body)
}

func TestIdentityEC2ExchangeAcceptsNativeJSONEncodings(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	object := `{"credentials":{"access":"unknown"}}`
	bom := append([]byte{0xef, 0xbb, 0xbf}, []byte(object)...)
	utf16 := []byte{0xff, 0xfe}
	for _, character := range []byte(object) {
		utf16 = append(utf16, character, 0)
	}
	for _, encoded := range [][]byte{bom, utf16} {
		status, _, body := request(t, f.instance, http.MethodPost, ec2TokenExchangePath, string(encoded),
			map[string]string{"X-Auth-Token": f.admin.TokenID, "Content-Type": "application/json"})
		assertEC2ExchangeError(t, status, body, http.StatusNotFound, "EC2 access key not found.")
		status, _, body = request(t, f.instance, http.MethodPost, ec2TokenExchangePath, string(encoded),
			map[string]string{"Content-Type": "application/json"})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	for _, actor := range []string{f.admin.TokenID, ""} {
		status, _, body := request(t, f.instance, http.MethodPost, ec2TokenExchangePath, string([]byte{0xff, 0xfe, '{'}),
			map[string]string{"X-Auth-Token": actor, "Content-Type": "application/json"})
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
}
