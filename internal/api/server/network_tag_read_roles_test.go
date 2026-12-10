package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tagReadTokenRoleNames(t *testing.T, client *gophercloud.ServiceClient) []string {
	t.Helper()
	auth, ok := client.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	granted, err := auth.ExtractRoles()
	require.NoError(t, err)
	names := make([]string, len(granted))
	for index, role := range granted {
		names[index] = role.Name
	}
	return names
}

func assertTagReadRoleDenied(t *testing.T, err error, member string) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	require.Equal(t, http.StatusForbidden, response.Actual)
	requireJSON(t, response.ResponseHeader)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"PolicyNotAuthorized","message":%q,"detail":""}}`,
		"rule:get_"+member+":tags is disallowed by policy"), string(response.Body))
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py
func TestGophercloudTagReadsDenyOwnedParentsWithoutEffectiveReader(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	const customRole = "tag-observer-without-reader"
	admin := domainAdminClient(t, instance, false)
	_, err := roles.Create(t.Context(), admin, roles.CreateOpts{Name: customRole}).Extract()
	require.NoError(t, err)
	for _, roleName := range []string{"service", customRole} {
		client := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), roleName)
		names := tagReadTokenRoleNames(t, client)
		require.Contains(t, names, roleName)
		require.NotContains(t, names, "reader")
		require.NotContains(t, names, "member")
		for _, parent := range parents {
			t.Run(roleName+"/"+parent.collection, func(t *testing.T) {
				baseline, err := parent.get(owner)
				require.NoError(t, err)
				for _, operation := range []struct {
					name string
					run  func() error
				}{
					{"list", func() error {
						_, err := attributestags.List(t.Context(), client, parent.collection, parent.id).Extract()
						return err
					}},
					{"confirm existing", func() error {
						_, err := attributestags.Confirm(t.Context(), client, parent.collection, parent.id,
							url.PathEscape("base%2F+")).Extract()
						return err
					}},
					{"confirm missing", func() error {
						_, err := attributestags.Confirm(t.Context(), client, parent.collection, parent.id, "missing-tag").Extract()
						return err
					}},
				} {
					t.Run(operation.name, func(t *testing.T) {
						assertTagReadRoleDenied(t, operation.run(), parent.member)
						current, err := parent.get(owner)
						require.NoError(t, err)
						assert.Equal(t, baseline, current)
						tags, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
						require.NoError(t, err)
						assert.Equal(t, []string{"base%2F+"}, tags)
					})
				}
			})
		}
	}
}

func TestGophercloudTagReadsUseEffectiveReaderAndNarrowLegacyServiceRoles(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	for _, roleName := range []string{"reader", "member", "manager", "admin", "advsvc"} {
		client := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), roleName)
		names := tagReadTokenRoleNames(t, client)
		if roleName == "advsvc" {
			require.NotContains(t, names, "reader")
		} else {
			require.Contains(t, names, "reader")
		}
		for _, parent := range parents {
			t.Run(roleName+"/"+parent.collection, func(t *testing.T) {
				baseline, err := parent.get(owner)
				require.NoError(t, err)
				allowed := roleName != "advsvc" || parent.member == "network" || parent.member == "port"
				listed, listErr := attributestags.List(t.Context(), client, parent.collection, parent.id).Extract()
				present, presentErr := attributestags.Confirm(t.Context(), client, parent.collection, parent.id,
					url.PathEscape("base%2F+")).Extract()
				missing, missingErr := attributestags.Confirm(t.Context(), client, parent.collection, parent.id, "missing-tag").Extract()
				if allowed {
					require.NoError(t, listErr)
					assert.Equal(t, []string{"base%2F+"}, listed)
					require.NoError(t, presentErr)
					assert.True(t, present)
					require.NoError(t, missingErr)
					assert.False(t, missing)
				} else {
					assertTagReadRoleDenied(t, listErr, parent.member)
					assertTagReadRoleDenied(t, presentErr, parent.member)
					assertTagReadRoleDenied(t, missingErr, parent.member)
				}
				current, err := parent.get(owner)
				require.NoError(t, err)
				assert.Equal(t, baseline, current)
				stored, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
				require.NoError(t, err)
				assert.Equal(t, []string{"base%2F+"}, stored)
			})
		}
	}
}
