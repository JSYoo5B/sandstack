package server_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/tasks/resources.py#L262-L266
func TestOrderMetadataNamesTheCreatorWire(t *testing.T) {
	k := newKeyManagerWire(t)
	order := func(kind, algorithm, creator string) map[string]any {
		return k.read(t, k.create(t, "/orders", `{"type":"`+kind+`","meta":{"algorithm":"`+algorithm+
			`","bit_length":256,"creator_id":`+creator+`}}`))
	}
	created := func(order map[string]any, reference string) map[string]any {
		require.Equal(t, "ACTIVE", order["status"], order["error_reason"])
		return k.read(t, strings.TrimPrefix(order[reference].(string), k.instance.URL+keyManagerPath))
	}
	usual := k.read(t, k.create(t, "/orders", `{"type":"key","meta":{"algorithm":"aes","bit_length":256}}`))

	named := order("key", "aes", `"someone"`)
	pair := order("asymmetric", "ec", `"someone"`)
	orphan := order("key", "aes", `null`)
	failed := order("key", "aes", `["someone"]`)

	assert.Equal(t, usual["creator_id"], created(usual, "secret_ref")["creator_id"])
	assert.Equal(t, usual["creator_id"], named["creator_id"])
	assert.Equal(t, "someone", created(named, "secret_ref")["creator_id"])
	assert.Equal(t, "someone", created(pair, "container_ref")["creator_id"])
	secret := created(orphan, "secret_ref")
	require.Contains(t, secret, "creator_id")
	assert.Nil(t, secret["creator_id"])
	assert.Equal(t, "ERROR", failed["status"])
	assert.Equal(t, "500", failed["error_status_code"])
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L258-L290
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/containers.py#L81-L103
func TestConsumersBeyondAPageOutliveTheirResourceWire(t *testing.T) {
	k := newKeyManagerWire(t)
	newQuotaAdmin(t, k).send(t, http.MethodPut, "/project-quotas/"+projectOf(t, k),
		`{"project_quotas":{"consumers":11}}`, http.StatusNoContent)
	for collection, resource := range map[string]struct{ body, consumer, kind string }{
		"/secrets":    {textSecret, `{"service":"image","resource_type":"image","resource_id":"{n}"}`, "SecretConsumer"},
		"/containers": {`{"type":"generic"}`, `{"name":"{n}","URL":"http://example.test"}`, "ContainerConsumer"},
	} {
		consume := func(path string, count int) {
			for n := range count {
				k.send(t, http.MethodPost, path+"/consumers",
					strings.ReplaceAll(resource.consumer, "{n}", strconv.Itoa(n)), http.StatusOK)
			}
		}
		onePage := k.create(t, collection, resource.body)
		consume(onePage, 10)
		k.send(t, http.MethodDelete, onePage, "", http.StatusNoContent)
		longer := k.create(t, collection, resource.body)
		consume(longer, 11)
		k.send(t, http.MethodDelete, longer, "", http.StatusNoContent)

		next := k.create(t, collection, resource.body)
		consume(next, 10)

		k.refuse(t, http.MethodPost, next+"/consumers", strings.ReplaceAll(resource.consumer, "{n}", "last"),
			http.StatusForbidden, resource.kind+" creation"+quotaRefusal)
	}
}
