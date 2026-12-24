package server_test

import (
	"net/http"
	"path"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/acls"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/containers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSharesAContainerWithAnotherProject(t *testing.T) {
	instance := startKeyManager(t, time.Now)
	client := keyManagerClient(t, authenticate(t, instance))
	second := createControlFixture(t, instance, secondFixtureBody)
	other := keyManagerClient(t, authenticateSecond(t, instance))
	created, err := containers.Create(t.Context(), client, containers.CreateOpts{
		Type: containers.GenericContainer, Name: "bundle",
	}).Extract()
	require.NoError(t, err)
	id := path.Base(created.ContainerRef)
	users, projectAccess := []string{second.UserID}, false

	before, err := acls.GetContainerACL(t.Context(), client, id).Extract()
	require.NoError(t, err)
	refusal := containers.Get(t.Context(), other, id).Err
	ref, err := acls.SetContainerACL(t.Context(), client, id, acls.SetOpts{{Type: "read", Users: &users}}).Extract()
	require.NoError(t, err)
	_, err = acls.UpdateContainerACL(t.Context(), client, id, acls.SetOpts{
		{Type: "read", ProjectAccess: &projectAccess},
	}).Extract()
	require.NoError(t, err)
	changed, err := acls.GetContainerACL(t.Context(), client, id).Extract()
	require.NoError(t, err)
	shared, err := containers.Get(t.Context(), other, id).Extract()
	require.NoError(t, err)
	require.NoError(t, acls.DeleteContainerACL(t.Context(), client, id).ExtractErr())
	after, err := acls.GetContainerACL(t.Context(), client, id).Extract()
	require.NoError(t, err)

	assert.Equal(t, acls.ACL{"read": {ProjectAccess: true}}, *before)
	assert.True(t, gophercloud.ResponseCodeIs(refusal, http.StatusForbidden), "%v", refusal)
	assert.Equal(t, created.ContainerRef+"/acl", string(*ref))
	assert.Equal(t, users, (*changed)["read"].Users)
	assert.False(t, (*changed)["read"].ProjectAccess)
	assert.False(t, (*changed)["read"].Created.IsZero())
	assert.False(t, (*changed)["read"].Updated.IsZero())
	assert.Equal(t, "bundle", shared.Name)
	assert.Equal(t, *before, *after)
}
