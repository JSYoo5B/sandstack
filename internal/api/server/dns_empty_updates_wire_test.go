package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L493-L531
func TestDNSEmptyZoneUpdateMovesOnlyItsTimeWire(t *testing.T) {
	w := newDNSWire(t)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))
	created, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.com.","email":"admin@example.com"}`, http.StatusAccepted)
	path := "/zones/" + created["id"].(string)

	w.send(http.MethodPatch, path, `{}`, http.StatusAccepted)
	updated, _ := w.send(http.MethodGet, path, "", http.StatusOK)

	assert.Nil(t, created["updated_at"])
	assert.NotNil(t, updated["updated_at"])
	assert.Equal(t, created["version"].(float64)+1, updated["version"])
	assert.Equal(t, created["serial"], updated["serial"])
	assert.Equal(t, "CREATE", updated["action"])
}
