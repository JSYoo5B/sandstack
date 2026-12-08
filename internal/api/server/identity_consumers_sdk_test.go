package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesOAuth1Consumers(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	created, err := oauth1.CreateConsumer(t.Context(), client, oauth1.CreateConsumerOpts{
		Description: "consumer%2F+설명",
	}).Extract()
	require.NoError(t, err)
	require.Regexp(t, `^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, created.ID)
	require.Regexp(t, `^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, created.Secret)
	assert.NotEqual(t, created.ID, created.Secret)
	want := oauth1.Consumer{ID: created.ID, Description: "consumer%2F+설명"}
	assert.Equal(t, want.Description, created.Description)
	read, err := oauth1.GetConsumer(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, read)
	list := func() []oauth1.Consumer {
		t.Helper()
		pages, err := oauth1.ListConsumers(client).AllPages(t.Context())
		require.NoError(t, err)
		items, err := oauth1.ExtractConsumers(pages)
		require.NoError(t, err)
		return items
	}
	assert.Equal(t, []oauth1.Consumer{want}, list())
	member := &gophercloud.ServiceClient{ProviderClient: authenticate(t, instance), Endpoint: client.Endpoint}
	_, err = oauth1.GetConsumer(t.Context(), member, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = oauth1.CreateConsumer(t.Context(), member, oauth1.CreateConsumerOpts{Description: "denied"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = oauth1.UpdateConsumer(t.Context(), member, created.ID, oauth1.UpdateConsumerOpts{Description: "denied"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = oauth1.DeleteConsumer(t.Context(), member, created.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	for _, description := range []string{"updated%2F+설명", ""} {
		updated, err := oauth1.UpdateConsumer(t.Context(), client, created.ID,
			oauth1.UpdateConsumerOpts{Description: description}).Extract()
		require.NoError(t, err)
		want.Description = description
		assert.Equal(t, &want, updated)
		assert.Equal(t, []oauth1.Consumer{want}, list())
	}
	require.NoError(t, oauth1.DeleteConsumer(t.Context(), client, created.ID).ExtractErr())
	_, err = oauth1.GetConsumer(t.Context(), client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, list())
}
