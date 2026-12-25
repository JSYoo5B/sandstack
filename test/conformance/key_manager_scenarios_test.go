package conformance

import (
	"context"
	"net/http"
	"path"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/containers"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func keyManagerSecrets(t *testing.T, env *Env) {
	env.RequireService("key-manager", openstack.NewKeyManagerV1)
	client := env.Primary().KeyManager()
	ctx := env.Ctx()

	created, err := secrets.Create(ctx, client, secrets.CreateOpts{
		Name: env.Name("secret"), Payload: "made-up", PayloadContentType: "text/plain",
		SecretType: secrets.PassphraseSecret,
	}).Extract()
	require.NoError(t, err)
	secretID := path.Base(created.SecretRef)
	env.Cleanup("secret "+secretID, func(ctx context.Context) error {
		return secrets.Delete(ctx, client, secretID).ExtractErr()
	})
	empty, err := secrets.Create(ctx, client, secrets.CreateOpts{Name: env.Name("empty")}).Extract()
	require.NoError(t, err)
	emptyID := path.Base(empty.SecretRef)
	env.Cleanup("secret "+emptyID, func(ctx context.Context) error {
		return secrets.Delete(ctx, client, emptyID).ExtractErr()
	})

	secret, err := secrets.Get(ctx, client, secretID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "passphrase", secret.SecretType)
	payload, err := secrets.GetPayload(ctx, client, secretID, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, "made-up", string(payload))
	pages, err := secrets.List(client, secrets.ListOpts{Name: env.Name("secret")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := secrets.ExtractSecrets(pages)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
	_, err = secrets.CreateMetadata(ctx, client, secretID, secrets.MetadataOpts{"purpose": "conformance"}).Extract()
	require.NoError(t, err)

	assertStatusCode(t, secrets.GetPayload(ctx, client, emptyID, nil).Err, http.StatusNotFound)
	_, typeErr := secrets.Create(ctx, client, secrets.CreateOpts{
		Name: env.Name("untyped"), Payload: "made-up",
	}).Extract()
	assertStatusCode(t, typeErr, http.StatusBadRequest)
	assertStatusCode(t, secrets.Update(ctx, client, secretID, secrets.UpdateOpts{
		ContentType: "text/plain", Payload: "again",
	}).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, secrets.Get(ctx, env.Alt().KeyManager(), secretID).Err, http.StatusForbidden)

	container, err := containers.Create(ctx, client, containers.CreateOpts{
		Type: containers.GenericContainer, Name: env.Name("bundle"),
		SecretRefs: []containers.SecretRef{{Name: "passphrase", SecretRef: created.SecretRef}},
	}).Extract()
	require.NoError(t, err)
	containerID := path.Base(container.ContainerRef)
	env.Cleanup("container "+containerID, func(ctx context.Context) error {
		return containers.Delete(ctx, client, containerID).ExtractErr()
	})
	shown, err := containers.Get(ctx, client, containerID).Extract()
	require.NoError(t, err)
	assert.Len(t, shown.SecretRefs, 1)
	pages, err = containers.List(client, containers.ListOpts{Name: env.Name("bundle")}).AllPages(ctx)
	require.NoError(t, err)
	bundles, err := containers.ExtractContainers(pages)
	require.NoError(t, err)
	assert.Len(t, bundles, 1)
	_, incompleteErr := containers.Create(ctx, client, containers.CreateOpts{
		Type: containers.RSAContainer, Name: env.Name("incomplete"),
		SecretRefs: []containers.SecretRef{{Name: "public_key", SecretRef: created.SecretRef}},
	}).Extract()
	assertStatusCode(t, incompleteErr, http.StatusBadRequest)

	require.NoError(t, containers.Delete(ctx, client, containerID).ExtractErr())
	require.NoError(t, secrets.Delete(ctx, client, secretID).ExtractErr())
	assertStatusCode(t, secrets.Get(ctx, client, secretID).Err, http.StatusNotFound)
}
