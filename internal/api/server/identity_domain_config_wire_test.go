package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newDomainConfigWireFixture(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domain := createWireDomain(t, instance, admin, `{"domain":{"name":"stored config domain"}}`)
	id, ok := domain["id"].(string)
	require.True(t, ok)
	return instance, admin, id
}

func domainConfigJSON(t *testing.T, config any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"config": config})
	require.NoError(t, err)
	return string(data)
}

func assertDomainConfigError(t *testing.T, body []byte, status int, message string) {
	t.Helper()
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
		status, http.StatusText(status), message), string(body))
}

func TestIdentityDomainConfigReplacesPatchesAndHidesSecrets(t *testing.T) {
	instance, admin, id := newDomainConfigWireFixture(t)
	path := "/domains/" + id + "/config"
	expect := func(method, suffix, payload string, wantStatus int, config any) []byte {
		t.Helper()
		status, headers, body := request(t, instance, method, identityPath+path+suffix, payload,
			map[string]string{"X-Auth-Token": admin})
		require.Equal(t, wantStatus, status, "%s", body)
		if method == http.MethodHead || status == http.StatusNoContent {
			assert.Empty(t, body)
		} else {
			requireJSON(t, headers)
		}
		if config != nil {
			assert.JSONEq(t, domainConfigJSON(t, config), string(body))
		}
		for _, secret := range []string{"secret-one-sentinel", "secret-two-sentinel", "secret-updated-sentinel"} {
			assert.NotContains(t, string(body), secret)
		}
		return body
	}
	missing := func(method, suffix, payload, item string) {
		t.Helper()
		body := expect(method, suffix, payload, http.StatusNotFound, nil)
		assertDomainConfigError(t, body, http.StatusNotFound,
			fmt.Sprintf("Could not find %s in domain configuration for domain %s.", item, id))
	}
	invalid := func(method, suffix, payload, reason string) {
		t.Helper()
		body := expect(method, suffix, payload, http.StatusForbidden, nil)
		assertDomainConfigError(t, body, http.StatusForbidden, "Invalid domain specific configuration: "+reason+".")
	}
	readable := map[string]any{
		"identity": map[string]any{"driver": "ldap"},
		"ldap":     map[string]any{"url": "ldaps://directory.example.test"},
	}
	expect(http.MethodPut, "", `{"config":{"identity":{"driver":"ldap"},`+
		`"ldap":{"url":"ldaps://directory.example.test","password":"secret-one-sentinel"}}}`,
		http.StatusCreated, readable)
	expect(http.MethodGet, "", "", http.StatusOK, readable)
	expect(http.MethodGet, "/identity", "", http.StatusOK, map[string]any{"identity": readable["identity"]})
	expect(http.MethodGet, "/identity/driver", "", http.StatusOK, map[string]any{"driver": "ldap"})
	for _, suffix := range []string{"", "/identity", "/identity/driver"} {
		expect(http.MethodHead, suffix, "", http.StatusOK, nil)
	}
	missing(http.MethodGet, "/ldap/password", "", "option password in group ldap")
	expect(http.MethodHead, "/ldap/password", "", http.StatusNotFound, nil)
	readable = map[string]any{"identity": map[string]any{"driver": "sql", "list_limit": 20}}
	expect(http.MethodPut, "", `{"config":{"identity":{"driver":"sql","list_limit":20}}}`,
		http.StatusOK, readable)
	missing(http.MethodGet, "/ldap", "", "group ldap")
	missing(http.MethodPatch, "/ldap", `{"config":{"ldap":{"url":"ignored"}}}`, "group ldap")
	ldap := map[string]any{"url": "ldaps://replacement.example.test"}
	readable["ldap"] = ldap
	expect(http.MethodPatch, "", `{"config":{"ldap":{"url":"ldaps://replacement.example.test",`+
		`"password":"secret-two-sentinel"}}}`, http.StatusOK, readable)
	ldap["user"], ldap["use_tls"], ldap["page_size"] = "cn=reader", false, 0
	ldap["user_filter"], ldap["user_tree_dn"] = "", nil
	ldap["user_attribute_ignore"] = []string{"uid", "mail"}
	expect(http.MethodPatch, "/ldap", `{"config":{"ldap":{"user":"cn=reader","use_tls":false,`+
		`"page_size":0,"user_filter":"","user_tree_dn":null,"user_attribute_ignore":["uid","mail"]}}}`,
		http.StatusOK, readable)
	readable["identity"].(map[string]any)["list_limit"] = nil
	expect(http.MethodPatch, "/identity/list_limit", `{"config":{"list_limit":null}}`, http.StatusOK, readable)
	ldap["url"] = "ldaps://changed.example.test/%2F+literal"
	expect(http.MethodPatch, "/ldap/url", `{"config":{"url":"ldaps://changed.example.test/%2F+literal"}}`,
		http.StatusOK, readable)
	expect(http.MethodPatch, "/ldap/password", `{"config":{"password":"secret-updated-sentinel"}}`,
		http.StatusOK, readable)
	missing(http.MethodGet, "/ldap/password", "", "option password in group ldap")
	missing(http.MethodGet, "/ldap/suffix", "", "option suffix in group ldap")
	missing(http.MethodPatch, "/ldap/suffix", `{"config":{"suffix":"dc=example"}}`, "option suffix in group ldap")
	invalid(http.MethodPut, "", `{"config":{"other":{"driver":"x"}}}`,
		"Group other is not supported for domain specific configurations")
	invalid(http.MethodPatch, "", `{"config":{"ldap":{"unknown":"x"}}}`,
		"Option unknown in group ldap is not supported for domain specific configurations")
	invalid(http.MethodPatch, "/ldap", `{"config":{"identity":{"driver":"sql"}}}`,
		"request to update group ldap, but config provided contains group identity instead")
	invalid(http.MethodPatch, "/ldap/url", `{"config":{"url":"x","user":"y"}}`,
		"Trying to update option url in group ldap, so that, and only that, option must be specified  in the config")
	expect(http.MethodGet, "", "", http.StatusOK, readable)
	for _, value := range []string{"false", "0", `""`, "null", "[]", "{}", "-0", "0e0", "0.00"} {
		var expected any
		require.NoError(t, json.Unmarshal([]byte(value), &expected))
		ldap["page_size"] = expected
		expect(http.MethodPatch, "/ldap/page_size", `{"config":{"page_size":`+value+`}}`, http.StatusOK, readable)
		missing(http.MethodDelete, "/ldap/page_size", "", "option page_size in group ldap")
		expect(http.MethodGet, "/ldap/page_size", "", http.StatusOK, map[string]any{"page_size": expected})
	}
	expect(http.MethodDelete, "/ldap/user", "", http.StatusNoContent, nil)
	delete(ldap, "user")
	expect(http.MethodGet, "", "", http.StatusOK, readable)
	expect(http.MethodDelete, "/ldap", "", http.StatusNoContent, nil)
	missing(http.MethodDelete, "/ldap", "", "group ldap")
	delete(readable, "ldap")
	expect(http.MethodGet, "", "", http.StatusOK, readable)
	expect(http.MethodDelete, "", "", http.StatusNoContent, nil)
	expect(http.MethodDelete, "", "", http.StatusNoContent, nil)
	missing(http.MethodGet, "", "", "any options")

	// Public reads preserve the literal; partial deletion evaluates substitution.
	placeholder := map[string]any{"ldap": map[string]any{"url": "%(password)s"}}
	expect(http.MethodPut, "", `{"config":{"ldap":{"url":"%(password)s","password":""}}}`,
		http.StatusCreated, placeholder)
	missing(http.MethodDelete, "/ldap/url", "", "option url in group ldap")
	expect(http.MethodGet, "", "", http.StatusOK, placeholder)
	expect(http.MethodDelete, "", "", http.StatusNoContent, nil)
	expect(http.MethodPut, "", `{"config":{"ldap":{"password":""}}}`, http.StatusCreated, map[string]any{})
	missing(http.MethodPatch, "/ldap/password", `{"config":{"password":"secret-updated-sentinel"}}`, "any options")
	expect(http.MethodPatch, "", `{"config":{"ldap":{"url":"%(password)s"}}}`, http.StatusOK, placeholder)
	expect(http.MethodDelete, "/ldap/url", "", http.StatusNoContent, nil)
	missing(http.MethodGet, "", "", "any options")
	expect(http.MethodPut, "", `{"config":{"ldap":{"password":"secret-two-sentinel"}}}`,
		http.StatusOK, map[string]any{})
	expect(http.MethodDelete, "", "", http.StatusNoContent, nil)
}

func TestIdentityDomainConfigPoliciesDefaultsAndLifecycleCleanup(t *testing.T) {
	instance, admin, id := newDomainConfigWireFixture(t)
	path := "/domains/" + id + "/config"
	status, body := keystoneRequest(t, instance, admin, http.MethodPut, path, `{"config":{"identity":{"driver":"sql"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	member := authenticate(t, instance).Token()
	reader := createGrantUser(t, instance, admin, "config-system-reader", "default")
	for _, scope := range []string{"/system", "/domains/default"} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPut,
			scope+"/users/"+reader+"/roles/"+readerRoleID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, systemReader, data := scopedUserToken(t, instance, reader, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	status, domainReader, data := scopedUserToken(t, instance, reader, `{"domain":{"id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	for _, token := range []string{admin, systemReader} {
		status, body := keystoneRequest(t, instance, token, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"config":{"identity":{"driver":"sql"}}}`, string(body))
		status, body = keystoneRequest(t, instance, token, http.MethodGet, "/domains/config/identity/default", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"config":{"identity":{"driver":"sql","list_limit":null}}}`, string(body))
		status, body = keystoneRequest(t, instance, token, http.MethodGet, "/domains/config/identity/driver/default", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"config":{"driver":"sql"}}`, string(body))
	}
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, "/domains/config/default", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var defaults struct {
		Config map[string]map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(body, &defaults))
	assert.Len(t, defaults.Config, 2)
	assert.Equal(t, map[string]any{"driver": "sql", "list_limit": nil}, defaults.Config["identity"])
	assert.Equal(t, "ldap://localhost", defaults.Config["ldap"]["url"])
	assert.Equal(t, "cn=example,cn=com", defaults.Config["ldap"]["suffix"])
	assert.NotContains(t, defaults.Config["ldap"], "password")
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, "/domains/config/ldap/password/default", "")
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	assertDomainConfigError(t, body, http.StatusForbidden,
		"Invalid domain specific configuration: Reading the default for option password in group ldap is not supported.")
	for _, test := range []struct{ method, suffix, payload, action string }{
		{http.MethodGet, "", "", "identity:get_domain_config"},
		{http.MethodPut, "", `{"config":{"identity":{"driver":"ldap"}}}`, "identity:create_domain_config"},
		{http.MethodPatch, "", `{"config":{"identity":{"driver":"ldap"}}}`, "identity:update_domain_config"},
		{http.MethodDelete, "", "", "identity:delete_domain_config"},
	} {
		for _, token := range []string{member, systemReader} {
			if token == systemReader && test.method == http.MethodGet {
				continue
			}
			status, body := keystoneRequest(t, instance, token, test.method, path+test.suffix, test.payload)
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, test.action), string(body))
		}
	}
	for _, token := range []string{member, systemReader, domainReader} {
		status, body := keystoneRequest(t, instance, token, http.MethodGet, "/domains/default/config/security_compliance", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"config":{"security_compliance":{"password_regex":null,"password_regex_description":null}}}`, string(body))
		status, body = keystoneRequest(t, instance, token, http.MethodGet,
			"/domains/default/config/security_compliance/password_regex", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"config":{"password_regex":null}}`, string(body))
	}
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, path+"/security_compliance", "")
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+id, `{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodDelete, "/domains/"+id, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, path, "")
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	assertDomainConfigError(t, body, http.StatusNotFound,
		"Could not find any options in domain configuration for domain "+id+".")
	status, body = keystoneRequest(t, instance, admin, http.MethodPut, "/domains/default/config",
		`{"config":{"identity":{"list_limit":0},"ldap":{"password":"reset-secret-sentinel"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, `{"config":{"identity":{"list_limit":0}}}`, string(body))
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, "/domains/default/config", "")
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	fresh := issueAdminToken(t, instance, "").ID
	status, body = keystoneRequest(t, instance, fresh, http.MethodGet, "/domains/default/config", "")
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	status, body = keystoneRequest(t, instance, fresh, http.MethodPut, "/domains/default/config",
		`{"config":{"identity":{"driver":"sql"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 applies the global
// JSON-object precheck before policy and legacy domain configuration parsing.
func TestIdentityDomainConfigLegacyJSONAndAuthorizationOrder(t *testing.T) {
	instance, admin, id := newDomainConfigWireFixture(t)
	path := "/domains/" + id + "/config"
	member := authenticate(t, instance).Token()
	status, _, body := request(t, instance, http.MethodPut, identityPath+path,
		`{"config":{"identity":{"driver":"sql"}}}`,
		map[string]string{"X-Auth-Token": admin, "Content-Type": "text/plain"})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assertDomainConfigError(t, body, http.StatusBadRequest, identityWrongMIMEMessage)
	status, body = keystoneRequest(t, instance, admin, http.MethodPut, path,
		`{"config":{"identity":{"driver":"sql"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, `{"config":{"identity":{"driver":"sql"}}}`, string(body))
	for _, test := range []struct {
		name, payload string
		status        int
		precheck      bool
	}{
		{"malformed JSON", "{", http.StatusBadRequest, true},
		{"empty body", "", http.StatusForbidden, false},
		{"false root", "false", http.StatusBadRequest, true},
		{"empty list root", "[]", http.StatusBadRequest, true},
		{"truthy bool root", "true", http.StatusBadRequest, true},
		{"truthy number root", "1", http.StatusBadRequest, true},
		{"truthy string root", `"x"`, http.StatusBadRequest, true},
		{"truthy list root", "[1]", http.StatusBadRequest, true},
		{"null config", `{"config":null}`, http.StatusForbidden, false},
		{"bool config", `{"config":true}`, http.StatusBadRequest, false},
		{"number config", `{"config":1}`, http.StatusBadRequest, false},
		{"string config", `{"config":"x"}`, http.StatusBadRequest, false},
		{"non-dictionary group", `{"config":{"ldap":1}}`, http.StatusForbidden, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPut, identityPath+path, test.payload,
				map[string]string{"X-Auth-Token": admin, "Content-Type": "application/json"})
			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, headers)
			var fault struct {
				Error struct {
					Code    int    `json:"code"`
					Title   string `json:"title"`
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(body, &fault))
			assert.Equal(t, test.status, fault.Error.Code)
			assert.Equal(t, http.StatusText(test.status), fault.Error.Title)
			assert.NotEmpty(t, fault.Error.Message)
			if test.status == http.StatusForbidden {
				reason := "No options specified"
				if test.name == "non-dictionary group" {
					reason = "The value of group ldap specified in the config should be a dictionary of options"
				}
				assertDomainConfigError(t, body, http.StatusForbidden,
					"Invalid domain specific configuration: "+reason+".")
			}
			if test.precheck {
				assertDomainConfigError(t, body, http.StatusBadRequest, identityInvalidJSONMessage)
			}
			status, body = keystoneRequest(t, instance, member, http.MethodPut, path, test.payload)
			if test.precheck {
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assertDomainConfigError(t, body, http.StatusBadRequest, identityInvalidJSONMessage)
			} else {
				require.Equal(t, http.StatusForbidden, status, "%s", body)
				assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:create_domain_config"), string(body))
			}
			status, body = keystoneRequest(t, instance, admin, http.MethodPut, "/domains/missing-domain-config/config", test.payload)
			if test.precheck {
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assertDomainConfigError(t, body, http.StatusBadRequest, identityInvalidJSONMessage)
			} else {
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assertDomainConfigError(t, body, http.StatusNotFound, "Could not find domain: missing-domain-config.")
			}
			status, body = keystoneRequest(t, instance, admin, http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, `{"config":{"identity":{"driver":"sql"}}}`, string(body))
		})
	}
}
