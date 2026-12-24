package server_test

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/oauth1.py#L29-L77
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L215-L249
func TestOAuth1TokenOfADisabledUserIsIssuedAndRefusedOnUse(t *testing.T) {
	var elapsed atomic.Int64
	instance := startServerWithClock(t, func() time.Time {
		return time.Now().Add(time.Duration(elapsed.Load()))
	})
	admin := domainAdminClient(t, instance, false)
	owner := createGrantUser(t, instance, admin.TokenID, "oauth-owner", "default")
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut,
		"/projects/"+bootstrapProjectID+"/users/"+owner+"/roles/"+adminRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, ownerToken, body := scopedUserToken(t, instance, owner, `{"project":{"id":"`+bootstrapProjectID+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	as := func(token string) *gophercloud.ServiceClient {
		return &gophercloud.ServiceClient{
			ProviderClient: &gophercloud.ProviderClient{TokenID: token}, Endpoint: admin.Endpoint,
		}
	}
	consumer, err := oauth1.CreateConsumer(t.Context(), admin, oauth1.CreateConsumerOpts{Description: "disabled owner"}).Extract()
	require.NoError(t, err)
	requested := requestOAuth1Token(t, as(ownerToken), consumer, oauth1.HMACSHA1)
	authorized, err := oauth1.AuthorizeToken(t.Context(), as(ownerToken), requested.OAuthToken,
		oauth1.AuthorizeTokenOpts{Roles: []oauth1.Role{{ID: adminRoleID}}}).Extract()
	require.NoError(t, err)
	access := exchangeOAuth1Token(t, as(ownerToken), consumer, requested, authorized.OAuthVerifier, oauth1.HMACSHA1)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, "/users/"+owner,
		`{"user":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	events := func() int {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodGet, "/OS-REVOKE/events", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Events []struct {
				UserID string `json:"user_id"`
			} `json:"events"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		count := 0
		for _, event := range listed.Events {
			if event.UserID == owner {
				count++
			}
		}
		return count
	}
	recorded := events()
	elapsed.Store(int64(2 * time.Second))

	created := oauth1.Create(t.Context(), as(""), oauth1.AuthOptions{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthToken: access.OAuthToken, OAuthTokenSecret: access.OAuthTokenSecret,
		OAuthSignatureMethod: oauth1.HMACSHA1,
	})
	issued, err := created.ExtractToken()

	require.NoError(t, err)
	user, err := created.ExtractUser()
	require.NoError(t, err)
	assert.Equal(t, owner, user.ID)
	assert.Equal(t, recorded, events(), "issuing records nothing")
	for range 2 {
		_, err = users.Get(t.Context(), as(issued.ID), owner).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	}
	assert.Equal(t, recorded+1, events(), "the first use records a revocation")
}
