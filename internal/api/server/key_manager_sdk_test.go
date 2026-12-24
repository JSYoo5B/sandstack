package server_test

import (
	"net/http"
	"path"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/acls"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/containers"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/orders"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func keyManagerClient(t *testing.T, provider *gophercloud.ProviderClient) *gophercloud.ServiceClient {
	t.Helper()
	client, err := openstack.NewKeyManagerV1(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	return client
}

func TestGophercloudStoresSecrets(t *testing.T) {
	instance := startKeyManager(t, time.Now)
	client := keyManagerClient(t, authenticate(t, instance))
	expiration := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

	created, err := secrets.Create(t.Context(), client, secrets.CreateOpts{
		Name: "example", Payload: "made-up", PayloadContentType: "text/plain",
		SecretType: secrets.PassphraseSecret, Expiration: &expiration,
	}).Extract()
	require.NoError(t, err)
	id := path.Base(created.SecretRef)
	secret, err := secrets.Get(t.Context(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, "passphrase", secret.SecretType)
	assert.Equal(t, map[string]string{"default": "text/plain"}, secret.ContentTypes)
	assert.True(t, expiration.Equal(secret.Expiration))
	payload, err := secrets.GetPayload(t.Context(), client, id, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, "made-up", string(payload))

	later, err := secrets.Create(t.Context(), client, secrets.CreateOpts{Name: "later"}).Extract()
	require.NoError(t, err)
	laterID := path.Base(later.SecretRef)
	require.NoError(t, secrets.Update(t.Context(), client, laterID, secrets.UpdateOpts{
		ContentType: "application/octet-stream", ContentEncoding: "base64", Payload: "bWFkZS11cA==",
	}).ExtractErr())
	payload, err = secrets.GetPayload(t.Context(), client, laterID, secrets.GetPayloadOpts{
		PayloadContentType: "application/octet-stream",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "made-up", string(payload))

	pages, err := secrets.List(client, secrets.ListOpts{
		Limit: 1, Sort: "name:asc",
		CreatedQuery: &secrets.DateQuery{Date: time.Now().Add(-time.Hour).UTC(), Filter: secrets.DateFilterGT},
	}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := secrets.ExtractSecrets(pages)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "example", listed[0].Name)
	assert.Equal(t, "later", listed[1].Name)

	require.NoError(t, secrets.Delete(t.Context(), client, id).ExtractErr())
	err = secrets.Get(t.Context(), client, id).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}

func TestGophercloudManagesSecretMetadata(t *testing.T) {
	client := keyManagerClient(t, authenticate(t, startKeyManager(t, time.Now)))
	created, err := secrets.Create(t.Context(), client, secrets.CreateOpts{Name: "example"}).Extract()
	require.NoError(t, err)
	id := path.Base(created.SecretRef)

	ref, err := secrets.CreateMetadata(t.Context(), client, id, secrets.MetadataOpts{"owner": "team"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.SecretRef+"/metadata", ref["metadata_ref"])
	require.NoError(t, secrets.CreateMetadatum(
		t.Context(), client, id, secrets.MetadatumOpts{Key: "zone", Value: "a"},
	).ExtractErr())
	updated, err := secrets.UpdateMetadatum(
		t.Context(), client, id, secrets.MetadatumOpts{Key: "zone", Value: "b"},
	).Extract()
	require.NoError(t, err)
	assert.Equal(t, "b", updated.Value)
	require.NoError(t, secrets.DeleteMetadatum(t.Context(), client, id, "owner").ExtractErr())
	metadata, err := secrets.GetMetadata(t.Context(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"zone": "b"}, metadata)
	zone, err := secrets.GetMetadatum(t.Context(), client, id, "zone").Extract()
	require.NoError(t, err)
	assert.Equal(t, "b", zone.Value)
}

func TestGophercloudManagesContainers(t *testing.T) {
	client := keyManagerClient(t, authenticate(t, startKeyManager(t, time.Now)))
	secret, err := secrets.Create(t.Context(), client, secrets.CreateOpts{Name: "example"}).Extract()
	require.NoError(t, err)
	created, err := containers.Create(t.Context(), client, containers.CreateOpts{
		Type: containers.GenericContainer, Name: "bundle",
	}).Extract()
	require.NoError(t, err)
	id := path.Base(created.ContainerRef)
	reference := containers.SecretRef{Name: "example", SecretRef: secret.SecretRef}

	_, err = containers.CreateSecretRef(t.Context(), client, id, reference).Extract()
	require.NoError(t, err)
	container, err := containers.Get(t.Context(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, []containers.SecretRef{reference}, container.SecretRefs)
	require.NoError(t, containers.DeleteSecretRef(t.Context(), client, id, reference).ExtractErr())

	container, err = containers.CreateConsumer(t.Context(), client, id, containers.CreateConsumerOpts{
		Name: "listener", URL: "https://example.test/listener",
	}).Extract()
	require.NoError(t, err)
	require.Len(t, container.Consumers, 1)
	pages, err := containers.ListConsumers(client, id, containers.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	consumers, err := containers.ExtractConsumers(pages)
	require.NoError(t, err)
	require.Len(t, consumers, 1)
	assert.Equal(t, "listener", consumers[0].Name)
	container, err = containers.DeleteConsumer(t.Context(), client, id, containers.DeleteConsumerOpts{
		Name: "listener", URL: "https://example.test/listener",
	}).Extract()
	require.NoError(t, err)
	assert.Empty(t, container.Consumers)

	pages, err = containers.List(client, containers.ListOpts{Name: "bundle"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := containers.ExtractContainers(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.NoError(t, containers.Delete(t.Context(), client, id).ExtractErr())
}

func TestGophercloudSharesASecretWithAnotherProject(t *testing.T) {
	instance := startKeyManager(t, time.Now)
	client := keyManagerClient(t, authenticate(t, instance))
	second := createControlFixture(t, instance, secondFixtureBody)
	other := keyManagerClient(t, authenticateSecond(t, instance))
	created, err := secrets.Create(t.Context(), client, secrets.CreateOpts{
		Payload: "made-up", PayloadContentType: "text/plain",
	}).Extract()
	require.NoError(t, err)
	id := path.Base(created.SecretRef)
	err = secrets.GetPayload(t.Context(), other, id, nil).Err
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden))

	users, projectAccess := []string{second.UserID}, false
	ref, err := acls.SetSecretACL(t.Context(), client, id, acls.SetOpts{{Type: "read", Users: &users}}).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.SecretRef+"/acl", string(*ref))
	_, err = acls.UpdateSecretACL(t.Context(), client, id, acls.SetOpts{
		{Type: "read", ProjectAccess: &projectAccess},
	}).Extract()
	require.NoError(t, err)

	acl, err := acls.GetSecretACL(t.Context(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, users, (*acl)["read"].Users)
	assert.False(t, (*acl)["read"].ProjectAccess)
	payload, err := secrets.GetPayload(t.Context(), other, id, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, "made-up", string(payload))
	require.NoError(t, acls.DeleteSecretACL(t.Context(), client, id).ExtractErr())
}

func TestGophercloudOrdersAKey(t *testing.T) {
	client := keyManagerClient(t, authenticate(t, startKeyManager(t, time.Now)))

	created, err := orders.Create(t.Context(), client, orders.CreateOpts{
		Type: orders.KeyOrder,
		Meta: orders.MetaOpts{Name: "volume key", Algorithm: "aes", BitLength: 256, Mode: "cbc"},
	}).Extract()
	require.NoError(t, err)
	id := path.Base(created.OrderRef)
	order, err := orders.Get(t.Context(), client, id).Extract()
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", order.Status)
	assert.Equal(t, 256, order.Meta.BitLength)
	key, err := secrets.GetPayload(t.Context(), client, path.Base(order.SecretRef), secrets.GetPayloadOpts{
		PayloadContentType: "application/octet-stream",
	}).Extract()
	require.NoError(t, err)
	assert.Len(t, key, 32)

	pages, err := orders.List(client, orders.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := orders.ExtractOrders(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.NoError(t, orders.Delete(t.Context(), client, id).ExtractErr())
}
