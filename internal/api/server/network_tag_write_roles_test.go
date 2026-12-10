package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertTagWriteRoleDenied(t *testing.T, err error, action, member string) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	require.Equal(t, http.StatusForbidden, response.Actual)
	requireJSON(t, response.ResponseHeader)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"PolicyNotAuthorized","message":%q,"detail":""}}`,
		"rule:"+action+"_"+member+":tags is disallowed by policy"), string(response.Body))
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py
// Tag policies apply before missing-tag and idempotence decisions on owned parents.
func TestGophercloudReaderCannotUpdateOrDeleteOwnedNeutronTags(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	reader := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), "reader")
	for _, parent := range parents {
		t.Run(parent.collection, func(t *testing.T) {
			baseline, err := parent.get(owner)
			require.NoError(t, err)
			for _, operation := range []struct {
				name, action string
				run          func() error
			}{
				{"replace unchanged", "update", func() error {
					_, err := attributestags.ReplaceAll(t.Context(), reader, parent.collection, parent.id,
						attributestags.ReplaceAllOpts{Tags: []string{"base%2F+"}}).Extract()
					return err
				}},
				{"add existing", "update", func() error {
					return attributestags.Add(t.Context(), reader, parent.collection, parent.id,
						url.PathEscape("base%2F+")).ExtractErr()
				}},
				{"delete missing", "delete", func() error {
					return attributestags.Delete(t.Context(), reader, parent.collection, parent.id, "missing-tag").ExtractErr()
				}},
			} {
				t.Run(operation.name, func(t *testing.T) {
					assertTagWriteRoleDenied(t, operation.run(), operation.action, parent.member)
					current, err := parent.get(reader)
					require.NoError(t, err)
					assert.Equal(t, baseline, current)
					tags, err := attributestags.List(t.Context(), reader, parent.collection, parent.id).Extract()
					require.NoError(t, err)
					assert.Equal(t, []string{"base%2F+"}, tags)
				})
			}
			require.NoError(t, attributestags.DeleteAll(t.Context(), owner, parent.collection, parent.id).ExtractErr())
			emptyBaseline, err := parent.get(owner)
			require.NoError(t, err)
			assertTagWriteRoleDenied(t,
				attributestags.DeleteAll(t.Context(), reader, parent.collection, parent.id).ExtractErr(), "delete", parent.member)
			current, err := parent.get(reader)
			require.NoError(t, err)
			assert.Equal(t, emptyBaseline, current, "denied clear of an empty set preserves timestamps and revision")
			tags, err := attributestags.List(t.Context(), reader, parent.collection, parent.id).Extract()
			require.NoError(t, err)
			assert.Empty(t, tags)
		})
	}
}

func TestGophercloudTagWriteRolesUseEffectiveMemberAndPortLegacyService(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	const replacement, single = "replaced%2F+", "single%2F+"
	for _, roleName := range []string{"member", "manager", "service", "advsvc"} {
		client := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), roleName)
		for _, parent := range parents {
			t.Run(roleName+"/"+parent.collection, func(t *testing.T) {
				_, err := attributestags.ReplaceAll(t.Context(), owner, parent.collection, parent.id,
					attributestags.ReplaceAllOpts{Tags: []string{"base%2F+"}}).Extract()
				require.NoError(t, err)
				baseline, err := parent.get(owner)
				require.NoError(t, err)
				allowed := roleName == "member" || roleName == "manager" || roleName == "advsvc" && parent.member == "port"
				for _, operation := range []struct {
					name, action string
					run          func() error
					expected     []string
				}{
					{"replace", "update", func() error {
						_, err := attributestags.ReplaceAll(t.Context(), client, parent.collection, parent.id,
							attributestags.ReplaceAllOpts{Tags: []string{replacement}}).Extract()
						return err
					}, []string{replacement}},
					{"add", "update", func() error {
						return attributestags.Add(t.Context(), client, parent.collection, parent.id, url.PathEscape(single)).ExtractErr()
					}, []string{replacement, single}},
					{"delete", "delete", func() error {
						return attributestags.Delete(t.Context(), client, parent.collection, parent.id, url.PathEscape(single)).ExtractErr()
					}, []string{replacement}},
					{"clear", "delete", func() error {
						return attributestags.DeleteAll(t.Context(), client, parent.collection, parent.id).ExtractErr()
					}, []string{}},
				} {
					t.Run(operation.name, func(t *testing.T) {
						err := operation.run()
						if !allowed {
							assertTagWriteRoleDenied(t, err, operation.action, parent.member)
							current, err := parent.get(owner)
							require.NoError(t, err)
							assert.Equal(t, baseline, current)
							tags, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
							require.NoError(t, err)
							assert.Equal(t, []string{"base%2F+"}, tags)
							return
						}
						require.NoError(t, err)
						actual, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
						require.NoError(t, err)
						assert.ElementsMatch(t, operation.expected, actual)
					})
				}
			})
		}
	}
}
