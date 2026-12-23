package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1869-L1897
func TestPortDeleteKeepsAnotherProjectsFloatingIP(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance)
	resources := createFloatingIPResources(t, member)
	admin := issueAdminToken(t, instance, "")
	require.NotEqual(t, tokenProjectID(t, member), admin.Project.ID)
	adminClient := adminNetworkClient(t, instance.URL, admin.ID)
	ctx := t.Context()
	attached, err := floatingips.Create(ctx, adminClient, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
		PortID:            resources.portID,
		ProjectID:         admin.Project.ID,
	}).Extract()
	require.NoError(t, err)

	status, headers, body := request(t, instance, http.MethodDelete,
		"/network/v2.0/ports/"+resources.portID, "", map[string]string{"X-Auth-Token": member.Token()})

	requireJSON(t, headers)
	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, `{"NeutronError":{"type":"FipAssociated","message":"Unable to complete the operation on port `+
		resources.portID+` because the port still has an associated floating IP.","detail":""}}`, string(body))
	status, _, body = request(t, instance, http.MethodDelete, "/network/v2.0/ports/"+resources.portID, "",
		map[string]string{"X-Auth-Token": member.Token(), "If-Match": "revision_number=0"})
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), `"FipAssociated"`)
	err = ports.Delete(ctx, resources.service, resources.portID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	read, err := floatingips.Get(ctx, adminClient, attached.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.portID, read.PortID)

	require.NoError(t, ports.Delete(ctx, adminClient, resources.portID).ExtractErr())
	read, err = floatingips.Get(ctx, adminClient, attached.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, read.PortID)
}
