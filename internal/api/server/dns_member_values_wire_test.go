package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDNSReadOnlyMembersCompareAsDesignateDoes(t *testing.T) {
	w := newDNSWire(t)
	path := "/zones/" + w.createZone("members.example.")

	fault, _ := w.send(http.MethodPatch, path, `{"created_at":null}`, http.StatusBadRequest)
	w.send(http.MethodPatch, path, `{"shared":0,"ttl":60}`, http.StatusAccepted)

	assert.Equal(t, "Provided object does not match schema. Keys ['created_at'] are not valid for zone",
		fault["message"])
}

func TestDNSIdentifiersFailAsDesignatesUUIDFieldDoes(t *testing.T) {
	w := newDNSWire(t)
	const prefix = "Provided object is not valid. Got "

	for resource, message := range map[string]string{
		`[]`: "a TypeError with message int() argument must be a string, " +
			"a bytes-like object or a real number, not 'list'",
		`-1`:   "an AttributeError with message 'int' object has no attribute 'replace'",
		`1e40`: "an AttributeError with message 'int' object has no attribute 'replace'",
		`"zz"`: "a ValueError error with message badly formed hexadecimal UUID string",
	} {
		t.Run(resource, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"name": "key", "algorithm": "hmac-md5", "secret": "s", "scope": "ZONE",
				"resource_id": json.RawMessage(resource),
			})
			require.NoError(t, err)

			fault, _ := w.send(http.MethodPost, "/tsigkeys", string(body), http.StatusBadRequest)

			assert.Equal(t, prefix+message, fault["message"])
		})
	}
}
