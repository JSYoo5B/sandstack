package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L896-L900
func TestSecurityGroupRuleNamesTheMissingRemoteGroup(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "parent"}).Extract()
	require.NoError(t, err)
	const remote = "4cd70774-cc67-4a87-9b39-7d1db38eb087"

	_, err = rules.Create(ctx, client, rules.CreateOpts{
		Direction: rules.DirIngress, EtherType: rules.EtherType4, SecGroupID: group.ID, RemoteGroupID: remote,
	}).Extract()

	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assert.Equal(t, http.StatusNotFound, response.Actual)
	assert.Contains(t, string(response.Body), "Security group "+remote+" does not exist")
}
