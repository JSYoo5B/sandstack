package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const revocationEventsPath = identityPath + "/OS-REVOKE/events"

type revocationEventsResponse struct {
	Events []map[string]string `json:"events"`
	Links  struct {
		Self     string  `json:"self"`
		Next     *string `json:"next"`
		Previous *string `json:"previous"`
	} `json:"links"`
}

func readRevocationEvents(t *testing.T, instance *httptest.Server, admin, query string) revocationEventsResponse {
	t.Helper()
	status, headers, body := request(t, instance, http.MethodGet, revocationEventsPath+query, "",
		map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var response revocationEventsResponse
	require.NoError(t, json.Unmarshal(body, &response))
	require.NotNil(t, response.Events)
	assert.Equal(t, instance.URL+revocationEventsPath, response.Links.Self)
	assert.Nil(t, response.Links.Next)
	assert.Nil(t, response.Links.Previous)
	return response
}

func revocationEventsMatching(events []map[string]string, key, value string) []map[string]string {
	var matches []map[string]string
	for _, event := range events {
		if event[key] == value {
			matches = append(matches, event)
		}
	}
	return matches
}

func assertRevocationEventTimes(t *testing.T, event map[string]string, before, after time.Time) {
	t.Helper()
	for _, key := range []string{"issued_before", "revoked_at"} {
		parsed, err := time.Parse("2006-01-02T15:04:05.000000Z", event[key])
		require.NoError(t, err, "%s", key)
		assert.False(t, parsed.Before(before.UTC().Truncate(time.Second)), "%s", key)
		assert.False(t, parsed.After(after.UTC()), "%s", key)
	}
	assert.NotContains(t, event, "id")
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 api/os_revoke.py
// exposes persisted events, independently of whether a matching token exists.
func TestIdentityRevocationEventsRecordRepeatedUserRevocation(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	user, err := users.Create(t.Context(), admin, users.CreateOpts{
		Name: "revocation-ledger-user", DomainID: "default", Password: "ledger-password",
	}).Extract()
	require.NoError(t, err)
	baseline := readRevocationEvents(t, instance, admin.TokenID, "")
	assert.Empty(t, revocationEventsMatching(baseline.Events, "user_id", user.ID))
	before := time.Now()
	for range 2 {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodDelete, "/users/"+user.ID+"/tokens", "")
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	after := time.Now()
	// Use the actual ServiceClient boundary even though Gophercloud has no OS-REVOKE entity client.
	var actual revocationEventsResponse
	response, err := admin.Get(t.Context(), admin.ServiceURL("OS-REVOKE", "events"), &actual, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)
	events := revocationEventsMatching(actual.Events, "user_id", user.ID)
	require.Len(t, events, 2)
	for _, event := range events {
		assertRevocationEventTimes(t, event, before, after)
		assert.Len(t, event, 3)
		assert.Equal(t, event["revoked_at"], event["issued_before"])
	}
	latest := events[0]["revoked_at"]
	if events[1]["revoked_at"] > latest {
		latest = events[1]["revoked_at"]
	}
	filtered := readRevocationEvents(t, instance, admin.TokenID, "?since="+url.QueryEscape(latest))
	assert.Empty(t, revocationEventsMatching(filtered.Events, "user_id", user.ID))
	first := readRevocationEvents(t, instance, admin.TokenID,
		"?since=&since=invalid-date&unknown=ignored")
	assert.Equal(t, actual.Events, first.Events)
	// Reset clears ledger entries along with invalidating the old administrator token.
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	admin = domainAdminClient(t, instance, false)
	reset := readRevocationEvents(t, instance, admin.TokenID, "")
	assert.Empty(t, reset.Events)
}

func TestIdentityRevocationEventsTokenAuditSelectors(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	for _, cascade := range []bool{true, false} {
		subject := authenticate(t, instance)
		authResult, ok := subject.GetAuthResult().(tokens.CreateResult)
		require.True(t, ok)
		var tokenBody struct {
			Token struct {
				AuditIDs []string `json:"audit_ids"`
			} `json:"token"`
		}
		require.NoError(t, authResult.Result.ExtractInto(&tokenBody))
		require.NotEmpty(t, tokenBody.Token.AuditIDs)
		auditID := tokenBody.Token.AuditIDs[0]
		before := time.Now()
		query := "?cascade=false"
		if cascade {
			query = "?cascade=true"
		}
		status, _, body := request(t, instance, http.MethodDelete, tokensPath+query, "",
			map[string]string{"X-Auth-Token": admin.TokenID, "X-Subject-Token": subject.Token()})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		after := time.Now()
		actual := readRevocationEvents(t, instance, admin.TokenID, "")
		auditEvents := revocationEventsMatching(actual.Events, "audit_id", auditID)
		require.Len(t, auditEvents, 1)
		assert.Len(t, auditEvents[0], 3)
		assertRevocationEventTimes(t, auditEvents[0], before, after)
		chainEvents := revocationEventsMatching(actual.Events, "audit_chain_id", auditID)
		if cascade {
			require.Len(t, chainEvents, 1)
			assert.Len(t, chainEvents[0], 3)
			assert.NotContains(t, chainEvents[0], "project_id")
			assert.NotContains(t, chainEvents[0], "domain_id")
			assertRevocationEventTimes(t, chainEvents[0], before, after)
		} else {
			assert.Empty(t, chainEvents)
		}
		validation := tokens.Get(t.Context(), admin, subject.Token())
		require.Error(t, validation.Err)
	}
}

func TestIdentityRevocationEventsPolicyAndSinceValidation(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	member := authenticate(t, instance)
	for _, actor := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {member.Token(), http.StatusForbidden}, {admin.TokenID, http.StatusBadRequest},
	} {
		status, _, body := request(t, instance, http.MethodGet, revocationEventsPath+"?since=invalid-date", "",
			map[string]string{"X-Auth-Token": actor.token})
		require.Equal(t, actor.status, status, "%s", body)
		if actor.status == http.StatusForbidden {
			assert.JSONEq(t, forbiddenBody("identity:list_revoke_events"), string(body))
		}
		if actor.status == http.StatusBadRequest {
			assertEC2ExchangeError(t, status, body, actor.status, "invalidate date format invalid-date")
		}
		status, _, body = request(t, instance, http.MethodGet, revocationEventsPath, "{",
			map[string]string{"X-Auth-Token": actor.token, "Content-Type": "application/json"})
		assertEC2ExchangeError(t, status, body, http.StatusBadRequest, identityInvalidJSONMessage)
	}
	status, _, body := request(t, instance, http.MethodGet,
		revocationEventsPath+"?since=invalid-date&since=", "", map[string]string{"X-Auth-Token": admin.TokenID})
	assertEC2ExchangeError(t, status, body, http.StatusBadRequest, "invalidate date format invalid-date")
	status, headers, body := request(t, instance, http.MethodHead, revocationEventsPath, "",
		map[string]string{"X-Auth-Token": admin.TokenID})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.Empty(t, body)
}

func TestIdentityRevocationEventsResourceDeletionSelectors(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	project, err := projects.Create(t.Context(), admin, projects.CreateOpts{
		Name: "revocation-event-project", DomainID: "default",
	}).Extract()
	require.NoError(t, err)
	consumer, err := oauth1.CreateConsumer(t.Context(), admin, oauth1.CreateConsumerOpts{
		Description: "revocation-event-consumer",
	}).Extract()
	require.NoError(t, err)
	before := time.Now()
	require.NoError(t, projects.Delete(t.Context(), admin, project.ID).ExtractErr())
	require.NoError(t, oauth1.DeleteConsumer(t.Context(), admin, consumer.ID).ExtractErr())
	after := time.Now()
	actual := readRevocationEvents(t, instance, admin.TokenID, "")
	for _, selector := range []struct{ key, id string }{
		{"project_id", project.ID}, {"OS-OAUTH1:consumer_id", consumer.ID},
	} {
		selected := revocationEventsMatching(actual.Events, selector.key, selector.id)
		require.Len(t, selected, 1)
		assert.Len(t, selected[0], 3)
		assertRevocationEventTimes(t, selected[0], before, after)
		assert.NotContains(t, selected[0], "consumer_id")
	}
}
