package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDNSTLDsLimitZoneNamesWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()
	zone := func(name string) string { return `{"name":"` + name + `","email":"admin@example.com"}` }

	w.send(http.MethodPost, "/tlds", `{"name":"com"}`, http.StatusForbidden)
	created, headers := admin.send(http.MethodPost, "/tlds", `{"name":"co.uk","description":"two labels"}`,
		http.StatusCreated)
	path := "/tlds/" + created["id"].(string)
	duplicate, _ := admin.send(http.MethodPost, "/tlds", `{"name":"co.uk"}`, http.StatusConflict)
	invalid, _ := admin.send(http.MethodPost, "/tlds", `{"name":"com."}`, http.StatusBadRequest)
	unnamed, _ := admin.send(http.MethodPost, "/tlds", `{}`, http.StatusBadRequest)
	listed, _ := admin.send(http.MethodGet, "/tlds?name=co.*", "", http.StatusOK)
	other, _ := w.send(http.MethodPost, "/zones", zone("example.com."), http.StatusBadRequest)
	same, _ := w.send(http.MethodPost, "/zones", zone("co.uk."), http.StatusBadRequest)
	// Administrators do not bypass the TLDs.
	admin.send(http.MethodPost, "/zones", zone("example.org."), http.StatusBadRequest)
	w.send(http.MethodPost, "/zones", zone("example.co.uk."), http.StatusAccepted)
	updated, _ := admin.send(http.MethodPatch, path, `{"name":"com"}`, http.StatusOK)
	w.send(http.MethodPost, "/zones", zone("example.com."), http.StatusAccepted)
	admin.send(http.MethodDelete, path, "", http.StatusNoContent)
	missing, _ := admin.send(http.MethodGet, path, "", http.StatusNotFound)
	w.send(http.MethodPost, "/zones", zone("example.org."), http.StatusAccepted)

	assert.Equal(t, w.instance.URL+dnsPath+path, headers.Get("Location"))
	assert.Equal(t, "two labels", created["description"])
	assert.Equal(t, "duplicate_tld", duplicate["type"])
	assert.Equal(t, "Provided object is not valid. Got a ValueError error with message com. is not a TLD",
		invalid["message"])
	assert.Equal(t, "invalid_object", unnamed["type"])
	assert.Len(t, listed["tlds"], 1)
	assert.NotContains(t, listed, "metadata")
	assert.Equal(t, "invalid_zone_name", other["type"])
	assert.Equal(t, "Invalid TLD", other["message"])
	assert.Equal(t, "Zone name cannot be the same as a TLD", same["message"])
	assert.Equal(t, "com", updated["name"])
	assert.NotNil(t, updated["updated_at"])
	assert.Equal(t, "tld_not_found", missing["type"])
}

func TestDNSBlacklistsBindMembersOnlyWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()
	const zone = `{"name":"www.example.com.","email":"admin@example.com"}`

	w.send(http.MethodGet, "/blacklists", "", http.StatusForbidden)
	created, _ := admin.send(http.MethodPost, "/blacklists", `{"pattern":"^www\\.","description":"no www"}`,
		http.StatusCreated)
	path := "/blacklists/" + created["id"].(string)
	invalid, _ := admin.send(http.MethodPost, "/blacklists", `{"pattern":"("}`, http.StatusBadRequest)
	refused, _ := w.send(http.MethodPost, "/zones", zone, http.StatusBadRequest)
	allowed, _ := admin.send(http.MethodPost, "/zones", zone, http.StatusAccepted)
	admin.send(http.MethodDelete, "/zones/"+allowed["id"].(string), "", http.StatusAccepted)
	admin.send(http.MethodPatch, path, `{"pattern":"^mail\\."}`, http.StatusOK)
	w.send(http.MethodPost, "/zones", zone, http.StatusAccepted)
	admin.send(http.MethodDelete, path, "", http.StatusNoContent)

	assert.Equal(t, "Provided object is not valid. Got a ValueError error with message "+
		"( is not a valid regular expression", invalid["message"])
	assert.Equal(t, "invalid_zone_name", refused["type"])
	assert.Equal(t, "Blacklisted zone name", refused["message"])
}

func TestDNSTSIGKeyRefusalsWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()
	zoneID := w.createZone("example.com.")
	key := func(secret, scope, resource string) string {
		return `{"name":"key","algorithm":"hmac-sha256","secret":"` + secret + `","scope":"` + scope +
			`","resource_id":"` + resource + `"}`
	}

	w.send(http.MethodPost, "/tsigkeys", key("c2VjcmV0", "ZONE", zoneID), http.StatusForbidden)
	empty, _ := admin.send(http.MethodPost, "/tsigkeys", key("", "ZONE", zoneID), http.StatusBadRequest)
	scope, _ := admin.send(http.MethodPost, "/tsigkeys", key("c2VjcmV0", "SERVER", zoneID), http.StatusBadRequest)
	pool, _ := admin.send(http.MethodPost, "/tsigkeys", key("c2VjcmV0", "POOL", zoneID), http.StatusBadRequest)
	created, _ := admin.send(http.MethodPost, "/tsigkeys", key("c2VjcmV0", "ZONE", zoneID), http.StatusCreated)
	duplicate, _ := admin.send(http.MethodPost, "/tsigkeys", key("c2VjcmV0", "ZONE", zoneID), http.StatusConflict)

	assert.Equal(t, []any{map[string]any{
		"path": []any{"type"}, "message": "'secret' should not be empty",
		"validator": "value", "validator_value": []any{"secret"},
	}}, empty["errors"])
	assert.Contains(t, scope["message"], "Field value SERVER is invalid")
	assert.Equal(t, "invalid_tsigkey", pool["type"])
	assert.Equal(t, "Resource ID "+zoneID+" is not a valid pool", pool["message"])
	assert.Equal(t, "c2VjcmV0", created["secret"])
	assert.Equal(t, "duplicate_tsigkey", duplicate["type"])
}
