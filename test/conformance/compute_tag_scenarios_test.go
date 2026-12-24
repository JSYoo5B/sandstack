package conformance

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/remoteconsoles"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/tags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func computeServerTags(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	client.Microversion = "2.26"
	ctx := env.Ctx()
	first := bootServer(t, env, fixture, env.Name("server-a"), nil)
	second := bootServer(t, env, fixture, env.Name("server-b"), nil)

	replaced, err := tags.ReplaceAll(ctx, client, first, tags.ReplaceAllOpts{Tags: []string{"blue", "web"}}).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"blue", "web"}, replaced)

	require.NoError(t, tags.Add(ctx, client, second, "web").ExtractErr())
	require.NoError(t, tags.Add(ctx, client, second, "web").ExtractErr())
	present, err := tags.Check(ctx, client, second, "web").Extract()
	require.NoError(t, err)
	absent, err := tags.Check(ctx, client, second, "blue").Extract()
	require.NoError(t, err)

	assert.True(t, present)
	assert.False(t, absent)

	names := "^" + env.Name("server-")
	for _, listing := range []struct {
		opts servers.ListOpts
		want []string
	}{
		{servers.ListOpts{Name: names, Tags: "blue,web"}, []string{first}},
		{servers.ListOpts{Name: names, TagsAny: "blue,web"}, []string{first, second}},
		{servers.ListOpts{Name: names, NotTags: "blue"}, []string{second}},
		{servers.ListOpts{Name: names, Tags: "web", Limit: 1}, []string{first, second}},
	} {
		pages, err := servers.List(client, listing.opts).AllPages(ctx)
		require.NoError(t, err)
		listed, err := servers.ExtractServers(pages)
		require.NoError(t, err)
		ids := make([]string, 0, len(listed))
		for _, server := range listed {
			ids = append(ids, server.ID)
		}

		assert.ElementsMatch(t, listing.want, ids)
	}

	require.NoError(t, tags.Delete(ctx, client, first, "blue").ExtractErr())
	assertStatusCode(t, tags.Delete(ctx, client, first, "blue").ExtractErr(), http.StatusNotFound)

	remaining, err := tags.List(ctx, client, first).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"web"}, remaining)

	require.NoError(t, tags.DeleteAll(ctx, client, first).ExtractErr())
	server, err := servers.Get(ctx, client, first).Extract()
	require.NoError(t, err)

	require.NotNil(t, server.Tags)
	assert.Empty(t, *server.Tags)

	_, err = tags.List(ctx, client, missingComputeID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func computeRemoteConsole(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	client.Microversion = "2.6"
	ctx := env.Ctx()
	id := bootServer(t, env, fixture, env.Name("server"), nil)
	opts := remoteconsoles.CreateOpts{
		Protocol: remoteconsoles.ConsoleProtocolVNC, Type: remoteconsoles.ConsoleTypeNoVNC,
	}

	console, err := remoteconsoles.Create(ctx, client, id, opts).Extract()
	require.NoError(t, err)
	env.Alias(console.URL, "console-url")

	assert.Equal(t, string(remoteconsoles.ConsoleTypeNoVNC), console.Type)
	assert.Contains(t, console.URL, "token")

	_, err = remoteconsoles.Create(ctx, client, missingComputeID, opts).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}
