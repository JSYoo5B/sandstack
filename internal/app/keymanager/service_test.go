package keymanager_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

const project = "project-a"

// repeatingKeys stands in for the random source with a fixed byte sequence.
var repeatingKeys = bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 64)

func newService(now *time.Time) *app.Service {
	next := 0
	return app.New(func() time.Time { return *now }, func() string {
		next++
		return fmt.Sprintf("id-%d", next)
	}, bytes.NewReader(repeatingKeys))
}

func keyOrder(algorithm string, bits int) domain.Order {
	return domain.Order{
		ProjectID: project, CreatorID: "creator", Type: domain.OrderKey,
		Spec: domain.KeySpec{Algorithm: algorithm, BitLength: bits},
	}
}

func TestKeyOrderReadsTheInjectedRandomSource(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	service := newService(&now)

	order := service.CreateOrder(keyOrder("AES", 128))

	require.Equal(t, domain.StatusActive, order.Status)
	secret, err := service.Secret(order.SecretID)
	require.NoError(t, err)
	assert.Equal(t, repeatingKeys[:16], []byte(secret.Payload))
	assert.Equal(t, domain.SecretTypeSymmetric, secret.Type)
	assert.Equal(t, "application/octet-stream", secret.ContentType)
	assert.Equal(t, "creator", secret.CreatorID)
}

func TestOrdersThatBarbicanCannotProcessEndInError(t *testing.T) {
	const unsupported = "Process TypeOrder issue seen - Secret generate supported plugin not found.."
	xts := "xts"
	tests := map[string]struct {
		order        domain.Order
		code, reason string
	}{
		"unknown algorithm": {keyOrder("blowfish", 128), "400", unsupported},
		"key pair algorithm": {
			keyOrder("rsa", 2048), "400", "Process TypeOrder issue seen - Requested algorithm is not supported.",
		},
		"length": {
			keyOrder("aes", 512), "500", "Process TypeOrder failure seen - please contact site administrator.",
		},
		"half length in XTS mode": {
			domain.Order{Type: domain.OrderKey, Spec: domain.KeySpec{Algorithm: "aes", BitLength: 192, Mode: &xts}},
			"500", "Process TypeOrder failure seen - please contact site administrator.",
		},
		"symmetric key pair": {
			domain.Order{Type: domain.OrderAsymmetric, Spec: domain.KeySpec{Algorithm: "aes", BitLength: 256}},
			"400", "Process TypeOrder issue seen - Requested algorithm is not supported.",
		},
		"key pair length": {
			domain.Order{Type: domain.OrderAsymmetric, Spec: domain.KeySpec{Algorithm: "rsa", BitLength: 1536}},
			"500", "Process TypeOrder failure seen - please contact site administrator.",
		},
		"ML-DSA key pair": {
			domain.Order{Type: domain.OrderAsymmetric, Spec: domain.KeySpec{Algorithm: "mldsa", BitLength: 44}},
			"500", "Process TypeOrder failure seen - please contact site administrator.",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			now := time.Now()

			order := newService(&now).CreateOrder(test.order)

			assert.Equal(t, domain.StatusError, order.Status)
			assert.Equal(t, test.code, order.ErrorStatusCode)
			assert.Equal(t, test.reason, order.ErrorReason)
			assert.Empty(t, order.SecretID)
			assert.Empty(t, order.ContainerID)
		})
	}
}

func TestHeldOrderWaitsUntilItIsFinished(t *testing.T) {
	now := time.Now()
	service := newService(&now)
	service.HoldOrders(true)
	completed := service.CreateOrder(keyOrder("aes", 256))
	failed := service.CreateOrder(keyOrder("aes", 256))
	require.Equal(t, domain.StatusPending, completed.Status)

	require.NoError(t, service.FinishOrder(completed.ID, false))
	require.NoError(t, service.FinishOrder(failed.ID, true))

	completed, err := service.Order(project, completed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusActive, completed.Status)
	failed, err = service.Order(project, failed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusError, failed.Status)
	assert.ErrorIs(t, service.FinishOrder(failed.ID, false), app.ErrOrderNotPending)
	assert.ErrorIs(t, service.FinishOrder("absent", false), app.ErrOrderNotFound)
}

func TestExpiredSecretIsNotFound(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	service := newService(&now)
	expiration := now.Add(time.Hour)
	secret := service.CreateSecret(domain.Secret{ProjectID: project, Expiration: &expiration})

	now = expiration

	_, err := service.Secret(secret.ID)
	assert.ErrorIs(t, err, app.ErrSecretNotFound)
	assert.Empty(t, service.Secrets(project))
}

func TestDeletedSecretLeavesItsContainers(t *testing.T) {
	now := time.Now()
	service := newService(&now)
	secret := service.CreateSecret(domain.Secret{ProjectID: project})
	container, err := service.CreateContainer(domain.Container{
		ProjectID: project, Type: domain.ContainerGeneric, Secrets: []domain.SecretReference{{SecretID: secret.ID}},
	})
	require.NoError(t, err)

	require.NoError(t, service.DeleteSecret(secret.ID, false))

	container, err = service.Container(container.ID)
	require.NoError(t, err)
	assert.Empty(t, container.Secrets)
}

func TestConsumerIsRemovedByItsProjectOrTheOwner(t *testing.T) {
	now := time.Now()
	service := newService(&now)
	secret := service.CreateSecret(domain.Secret{ProjectID: project})
	consumer := domain.SecretConsumer{
		ProjectID: "project-b", Service: "service", ResourceType: "type", ResourceID: "resource",
	}
	_, err := service.AddSecretConsumer(secret.ID, consumer)
	require.NoError(t, err)
	repeated, err := service.AddSecretConsumer(secret.ID, consumer)
	require.NoError(t, err)
	require.Len(t, repeated.Consumers, 1)

	stranger := consumer
	stranger.ProjectID = "project-c"
	_, err = service.RemoveSecretConsumer(secret.ID, stranger)
	require.ErrorIs(t, err, app.ErrConsumerOwnershipMismatch)
	assert.ErrorIs(t, service.DeleteSecret(secret.ID, true), app.ErrSecretHasConsumers)

	owner := consumer
	owner.ProjectID = project
	changed, err := service.RemoveSecretConsumer(secret.ID, owner)
	require.NoError(t, err)
	assert.Empty(t, changed.Consumers)
}

func TestReturnedSecretDoesNotShareState(t *testing.T) {
	now := time.Now()
	service := newService(&now)
	payload := domain.Payload("made-up")
	secret := service.CreateSecret(domain.Secret{
		ProjectID: project, ContentType: "text/plain", Payload: payload, Metadata: map[string]string{"key": "value"},
	})

	payload[0] = 'X'
	secret.Payload[1] = 'X'
	secret.Metadata["key"] = "changed"

	stored, err := service.Secret(secret.ID)
	require.NoError(t, err)
	assert.Equal(t, "made-up", string(stored.Payload))
	assert.Equal(t, "value", stored.Metadata["key"])
}

func TestPayloadIsNotPrinted(t *testing.T) {
	secret := domain.Secret{Payload: domain.Payload("made-up")}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		assert.NotContains(t, fmt.Sprintf(verb, secret.Payload), "made-up", verb)
		assert.NotContains(t, fmt.Sprintf(verb, secret), "made-up", verb)
		assert.NotContains(t, fmt.Sprintf(verb, secret), "6d6164652d7570", verb)
	}
}

func TestSecretPolicy(t *testing.T) {
	enforcer, err := app.NewPolicy()
	require.NoError(t, err)
	caller := func(user, projectID string, roles ...string) policy.Credentials {
		return policy.Credentials{UserID: user, ProjectID: projectID, Roles: roles}
	}
	open := domain.Secret{ProjectID: project, CreatorID: "creator"}
	private := domain.Secret{ProjectID: project, CreatorID: "creator", ACL: &domain.ACL{Users: []string{"friend"}}}

	tests := map[string]struct {
		action string
		caller policy.Credentials
		secret domain.Secret
		want   bool
	}{
		"member decrypts":                  {"secret:decrypt", caller("other", project, "member"), open, true},
		"reader does not decrypt":          {"secret:decrypt", caller("other", project, "reader"), open, false},
		"other project does not decrypt":   {"secret:decrypt", caller("other", "project-b", "member"), open, false},
		"creator decrypts private":         {"secret:decrypt", caller("creator", project, "member"), private, true},
		"member does not decrypt private":  {"secret:decrypt", caller("other", project, "member"), private, false},
		"admin decrypts private":           {"secret:decrypt", caller("other", project, "admin"), private, true},
		"listed user decrypts":             {"secret:decrypt", caller("friend", "project-b", "reader"), private, true},
		"listed user does not delete":      {"secret:delete", caller("friend", "project-b", "member"), private, false},
		"other project's admin reads":      {"secret:get", caller("other", "project-b", "admin"), private, true},
		"other project's admin is blocked": {"secret:decrypt", caller("other", "project-b", "admin"), private, false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, enforcer.AllowsSecret(test.action, test.caller, test.secret))
		})
	}
}
