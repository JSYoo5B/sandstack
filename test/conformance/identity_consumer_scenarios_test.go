package conformance

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityOAuth1Consumers(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()
	description := strings.Repeat("界", 64)

	createdResult := oauth1.CreateConsumer(ctx, identity, oauth1.CreateConsumerOpts{Description: description})
	created, err := createdResult.Extract()
	require.NoError(t, err)
	env.Cleanup("OAuth1 consumer "+created.ID, func(ctx context.Context) error {
		return oauth1.DeleteConsumer(ctx, identity, created.ID).ExtractErr()
	})
	require.NotEmpty(t, created.ID)
	require.NotEmpty(t, created.Secret)
	env.Alias(created.ID, "oauth1-consumer")
	env.Alias(created.Secret, "oauth1-consumer-secret")
	assert.Equal(t, description, created.Description)
	var createdBody struct {
		Consumer map[string]any `json:"consumer"`
	}
	require.NoError(t, createdResult.ExtractInto(&createdBody))
	assert.Equal(t, created.Secret, createdBody.Consumer["secret"])
	assert.Equal(t, map[string]any{"self": identity.ServiceURL("OS-OAUTH1", "consumers", created.ID)},
		createdBody.Consumer["links"])

	readResult := oauth1.GetConsumer(ctx, identity, created.ID)
	read, err := readResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, read.ID)
	assert.Equal(t, description, read.Description)
	assert.Empty(t, read.Secret)
	var readBody struct {
		Consumer map[string]any `json:"consumer"`
	}
	require.NoError(t, readResult.ExtractInto(&readBody))
	assert.NotContains(t, readBody.Consumer, "secret")

	// Consumers have no list filters. Check the owned record without recording
	// unrelated consumers that may exist on a reference cloud.
	env.Quietly(func() {
		pages, err := oauth1.ListConsumers(identity).AllPages(ctx)
		require.NoError(t, err)
		listed, err := oauth1.ExtractConsumers(pages)
		require.NoError(t, err)
		var own []oauth1.Consumer
		for _, consumer := range listed {
			assert.Empty(t, consumer.Secret)
			if consumer.ID == created.ID {
				own = append(own, consumer)
			}
		}
		require.Len(t, own, 1)
		assert.Equal(t, description, own[0].Description)

		var unfiltered struct {
			Consumers []map[string]any `json:"consumers"`
			Links     map[string]any   `json:"links"`
		}
		_, err = identity.Get(ctx, identity.ServiceURL("OS-OAUTH1", "consumers")+
			"?description=absent&limit=0&marker=absent", &unfiltered, nil)
		require.NoError(t, err)
		found := false
		for _, consumer := range unfiltered.Consumers {
			assert.NotContains(t, consumer, "secret")
			found = found || consumer["id"] == created.ID
		}
		assert.True(t, found, "consumer listing ignores query filters and pagination")
		assert.Contains(t, unfiltered.Links, "next")
		assert.Nil(t, unfiltered.Links["next"])
		assert.Nil(t, unfiltered.Links["previous"])
	})

	updatedResult := oauth1.UpdateConsumer(ctx, identity, created.ID,
		oauth1.UpdateConsumerOpts{Description: "updated consumer"})
	updated, err := updatedResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, "updated consumer", updated.Description)
	assert.Empty(t, updated.Secret)
	readBody.Consumer = nil
	require.NoError(t, updatedResult.ExtractInto(&readBody))
	assert.NotContains(t, readBody.Consumer, "secret")

	url := identity.ServiceURL("OS-OAUTH1", "consumers", created.ID)
	readBody.Consumer = nil
	_, err = identity.Patch(ctx, url, map[string]any{"consumer": map[string]any{
		"description": nil, "conformance_data": map[string]any{"initial": true},
	}}, &readBody, nil)
	require.NoError(t, err)
	assert.Contains(t, readBody.Consumer, "description")
	assert.Nil(t, readBody.Consumer["description"])
	assert.NotContains(t, readBody.Consumer, "secret")
	assert.Equal(t, map[string]any{"initial": true}, readBody.Consumer["conformance_data"])
	readBody.Consumer = nil
	_, err = identity.Patch(ctx, url, map[string]any{"consumer": map[string]any{
		"conformance_label": "merged",
	}}, &readBody, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"initial": true}, readBody.Consumer["conformance_data"])
	assert.Equal(t, "merged", readBody.Consumer["conformance_label"])
	assert.Nil(t, readBody.Consumer["description"])
	assert.NotContains(t, readBody.Consumer, "secret")

	_, err = oauth1.UpdateConsumer(ctx, identity, created.ID,
		oauth1.UpdateConsumerOpts{Description: strings.Repeat("界", 65)}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = identity.Patch(ctx, url,
		map[string]any{"consumer": map[string]any{"secret": nil}}, nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = oauth1.GetConsumer(ctx, member, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = oauth1.ListConsumers(member).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = oauth1.CreateConsumer(ctx, member, oauth1.CreateConsumerOpts{Description: "member consumer"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = oauth1.UpdateConsumer(ctx, member, created.ID,
		oauth1.UpdateConsumerOpts{Description: "member update"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = oauth1.DeleteConsumer(ctx, member, created.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	readBody.Consumer = nil
	readResult = oauth1.GetConsumer(ctx, identity, created.ID)
	require.NoError(t, readResult.ExtractInto(&readBody))
	assert.Nil(t, readBody.Consumer["description"])
	assert.Equal(t, "merged", readBody.Consumer["conformance_label"])
	assert.NotContains(t, readBody.Consumer, "secret")
	require.NoError(t, oauth1.DeleteConsumer(ctx, identity, created.ID).ExtractErr())
	_, err = oauth1.GetConsumer(ctx, identity, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = oauth1.DeleteConsumer(ctx, identity, created.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
