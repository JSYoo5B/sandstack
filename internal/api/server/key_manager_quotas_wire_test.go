package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const quotaRefusal = " issue seen - Creation not allowed because a quota has been reached."

func newQuotaAdmin(t *testing.T, k keyManagerWire) keyManagerWire {
	t.Helper()
	return k.as(issueAdminToken(t, k.instance, "").ID)
}

func TestProjectQuotasWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin, project := newQuotaAdmin(t, k), projectOf(t, k)
	quotas := "/project-quotas/" + project
	unlimited := map[string]any{
		"secrets": -1.0, "orders": -1.0, "containers": -1.0, "consumers": -1.0, "cas": -1.0,
	}
	require.Equal(t, map[string]any{"quotas": unlimited}, k.read(t, "/quotas"))
	require.Equal(t, map[string]any{"project_quotas": []any{}, "total": 0.0}, admin.read(t, "/project-quotas"))
	admin.refuse(t, http.MethodGet, quotas, "", http.StatusNotFound, "Project quotas not found.")

	admin.send(t, http.MethodPut, quotas, `{"project_quotas":{"secrets":5,"orders":0}}`, http.StatusNoContent)
	// A second request keeps the limits that it does not name.
	admin.send(t, http.MethodPut, quotas, `{"project_quotas":{"secrets":7}}`, http.StatusNoContent)

	configured := map[string]any{"secrets": 7.0, "orders": 0.0, "containers": nil, "consumers": nil, "cas": nil}
	assert.Equal(t, map[string]any{"project_quotas": configured}, admin.read(t, quotas))
	assert.Equal(t, map[string]any{"quotas": map[string]any{
		"secrets": 7.0, "orders": 0.0, "containers": -1.0, "consumers": -1.0, "cas": -1.0,
	}}, k.read(t, "/quotas"))
	assert.Equal(t, map[string]any{"total": 1.0, "project_quotas": []any{
		map[string]any{"project_id": project, "project_quotas": configured},
	}}, admin.read(t, "/project-quotas"))

	admin.send(t, http.MethodDelete, quotas, "", http.StatusNoContent)
	admin.refuse(t, http.MethodDelete, quotas, "", http.StatusNotFound, "Project quotas not found.")
	assert.Equal(t, map[string]any{"quotas": unlimited}, k.read(t, "/quotas"))
}

func TestProjectQuotasRequireAnAdministratorWire(t *testing.T) {
	k := newKeyManagerWire(t)
	const refusal = "Project Quotas attempt not allowed - please review your user/project privileges"
	quotas := "/project-quotas/" + projectOf(t, k)

	k.refuse(t, http.MethodGet, "/project-quotas", "", http.StatusForbidden, refusal)
	k.refuse(t, http.MethodGet, quotas, "", http.StatusForbidden, refusal)
	k.refuse(t, http.MethodPut, quotas, `{"project_quotas":{"secrets":1}}`, http.StatusForbidden, refusal)
	k.refuse(t, http.MethodDelete, quotas, "", http.StatusForbidden, refusal)
	k.as(computeRoleToken(t, k.instance, projectOf(t, k), "reader")).read(t, "/quotas")
}

func TestProjectQuotasValidationWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	const prefix = "Provided object does not match schema 'Project Quota': "

	for body, description := range map[string]string{
		"":   "Project Quotas issue seen - No data supplied to process..",
		`{}`: prefix + "'project_quotas' is a required property. Invalid property: 'None'",
		`{"project_quotas":{"secrets":"5"}}`: prefix +
			"'5' is not of type 'integer'. Invalid property: 'project_quotas'",
		`{"project_quotas":{"keys":5}}`: prefix + "Additional properties are not allowed ('keys' was unexpected). " +
			"Invalid property: 'project_quotas'",
	} {
		admin.refuse(t, http.MethodPut, "/project-quotas/p", body, http.StatusBadRequest, description,
			map[string]string{"Content-Type": "application/json"})
	}
	assert.Equal(t, 0.0, admin.read(t, "/project-quotas")["total"])
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/hrefs.py#L90-L149
func TestProjectQuotasPagingWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	for _, project := range []string{"a", "b", "c"} {
		admin.send(t, http.MethodPut, "/project-quotas/"+project, `{"project_quotas":{}}`, http.StatusNoContent)
	}

	page := admin.read(t, "/project-quotas?limit=1&offset=1&other=1")

	base := k.instance.URL + keyManagerPath + "/project_quotas?limit=1&offset="
	assert.Equal(t, base+"0", page["previous"])
	assert.Equal(t, base+"2", page["next"])
	listed := page["project_quotas"].([]any)
	require.Len(t, listed, 1)
	assert.Equal(t, "b", listed[0].(map[string]any)["project_id"])
}

func TestQuotasLimitCreationWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	secret := k.create(t, "/secrets", textSecret)
	container := k.create(t, "/containers", `{"type":"generic"}`)
	admin.send(t, http.MethodPut, "/project-quotas/"+projectOf(t, k),
		`{"project_quotas":{"secrets":1,"containers":1,"orders":1,"consumers":1}}`, http.StatusNoContent)

	// The secret of an order is not limited.
	const order = `{"type":"key","meta":{"algorithm":"aes","bit_length":128}}`
	require.Equal(t, "ACTIVE", k.read(t, k.create(t, "/orders", order))["status"])
	k.refuse(t, http.MethodPost, "/orders", order, http.StatusForbidden, "Order creation"+quotaRefusal)
	k.refuse(t, http.MethodPost, "/secrets", textSecret, http.StatusForbidden, "Secret creation"+quotaRefusal)
	// The quota is checked before the referenced secrets, but after the request itself.
	k.refuse(t, http.MethodPost, "/containers", `{"type":"generic","secret_refs":[{"secret_ref":"`+
		k.instance.URL+keyManagerPath+`/secrets/absent"}]}`, http.StatusForbidden, "Container creation"+quotaRefusal)
	k.refuse(t, http.MethodPost, "/secrets", `{`, http.StatusBadRequest, "Malformed JSON")

	// Secrets and containers count their consumers separately.
	const secretConsumer = `{"service":"image","resource_type":"image","resource_id":"1"}`
	const containerConsumer = `{"name":"balancer","URL":"http://example.test"}`
	k.send(t, http.MethodPost, secret+"/consumers", secretConsumer, http.StatusOK)
	k.refuse(t, http.MethodPost, secret+"/consumers", secretConsumer, http.StatusForbidden,
		"SecretConsumer creation"+quotaRefusal)
	k.send(t, http.MethodPost, container+"/consumers", containerConsumer, http.StatusOK)
	k.refuse(t, http.MethodPost, container+"/consumers", containerConsumer, http.StatusForbidden,
		"ContainerConsumer creation"+quotaRefusal)
}

func TestQuotasLimitOneProjectUntilResetWire(t *testing.T) {
	k := newKeyManagerWire(t)
	newQuotaAdmin(t, k).send(t, http.MethodPut, "/project-quotas/"+projectOf(t, k),
		`{"project_quotas":{"secrets":0}}`, http.StatusNoContent)
	createControlFixture(t, k.instance, secondFixtureBody)
	k.as(authenticateSecond(t, k.instance).Token()).create(t, "/secrets", textSecret)
	k.refuse(t, http.MethodPost, "/secrets", textSecret, http.StatusForbidden, "Secret creation"+quotaRefusal)

	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)

	k.as(authenticate(t, k.instance).Token()).create(t, "/secrets", textSecret)
}
