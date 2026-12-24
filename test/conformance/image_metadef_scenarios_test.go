package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The scenario adds no resource type association, because Glance keeps a new
// resource type after its namespace is deleted.
func imageAdminMetadefs(t *testing.T, env *Env) {
	admin := env.Admin().Image()
	member := env.Primary().Image()
	ctx := env.Ctx()
	name := env.Name("namespace")
	namespaces := func(client *gophercloud.ServiceClient) string {
		return client.ServiceURL("metadefs", "namespaces")
	}
	path := func(client *gophercloud.ServiceClient, parts ...string) string {
		return client.ServiceURL(append([]string{"metadefs", "namespaces", name}, parts...)...)
	}
	// A client call stores its body in the options, so each request needs new ones.
	expecting := func(code int) *gophercloud.RequestOpts {
		return &gophercloud.RequestOpts{OkCodes: []int{code}}
	}
	body := map[string]any{
		"namespace": name, "display_name": "Conformance", "visibility": "public",
	}
	var result map[string]any

	_, err := member.Post(ctx, namespaces(member), body, &result, expecting(http.StatusCreated))

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = admin.Post(ctx, namespaces(admin), body, &result, expecting(http.StatusCreated))
	require.NoError(t, err)
	env.Cleanup("metadata namespace "+name, func(ctx context.Context) error {
		_, err := admin.Delete(ctx, path(admin), expecting(http.StatusNoContent))
		return err
	})
	_, err = admin.Post(ctx, namespaces(admin), body, &result, expecting(http.StatusCreated))

	assertStatusCode(t, err, http.StatusConflict)

	property := map[string]any{
		"name": "sscf_level", "title": "Level", "type": "integer", "minimum": 1, "maximum": 5,
	}
	_, err = admin.Post(ctx, path(admin, "properties"), property, &result, expecting(http.StatusCreated))
	require.NoError(t, err)
	_, err = admin.Post(ctx, path(admin, "objects"), map[string]any{
		"name": "sscf_object", "description": "conformance object",
	}, &result, expecting(http.StatusCreated))
	require.NoError(t, err)
	_, err = admin.Post(ctx, path(admin, "tags", "sscf-tag"), nil, &result, expecting(http.StatusCreated))
	require.NoError(t, err)

	var detail struct {
		Namespace  string                    `json:"namespace"`
		Properties map[string]map[string]any `json:"properties"`
		Objects    []map[string]any          `json:"objects"`
		Tags       []map[string]any          `json:"tags"`
	}
	_, err = member.Get(ctx, path(member), &detail, nil)
	require.NoError(t, err)

	assert.Equal(t, name, detail.Namespace)
	assert.Contains(t, detail.Properties, "sscf_level")
	assert.Len(t, detail.Objects, 1)
	assert.Len(t, detail.Tags, 1)

	property["title"] = "Service level"
	_, err = admin.Put(ctx, path(admin, "properties", "sscf_level"), property, &result, expecting(http.StatusOK))
	require.NoError(t, err)
	var read map[string]any
	_, err = member.Get(ctx, path(member, "properties", "sscf_level"), &read, nil)
	require.NoError(t, err)

	assert.Equal(t, "Service level", read["title"])

	_, err = admin.Put(ctx, path(admin), map[string]any{
		"namespace": name, "display_name": "Renamed", "visibility": "private",
	}, &result, expecting(http.StatusOK))
	require.NoError(t, err)
	_, err = member.Get(ctx, path(member), nil, nil)

	assertStatusCode(t, err, http.StatusNotFound)

	_, err = admin.Delete(ctx, path(admin, "objects", "sscf_object"), expecting(http.StatusNoContent))
	require.NoError(t, err)
	_, err = admin.Delete(ctx, path(admin), expecting(http.StatusNoContent))
	require.NoError(t, err)
	_, err = admin.Get(ctx, path(admin), nil, nil)

	assertStatusCode(t, err, http.StatusNotFound)
}
