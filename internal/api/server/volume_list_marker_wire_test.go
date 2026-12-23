package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
func TestInvalidListFiltersSkipTheMarkerLookupWire(t *testing.T) {
	w := newCompletedOperationsWire(t)

	for _, path := range []string{"/volumes", "/volumes/detail", "/snapshots", "/backups"} {
		body := w.asAdmin(http.MethodGet, path+"?marker=missing&sort=bogus&nonsense=1", "", http.StatusOK)

		assert.NotEmpty(t, body, path)
		w.asAdmin(http.MethodGet, path+"?marker=missing", "", http.StatusNotFound)
	}
	w.asAdmin(http.MethodGet, "/volumes?marker=missing&metadata=plain", "", http.StatusOK)
	w.asAdmin(http.MethodGet, "/volumes?marker=missing&cluster_name=other", "", http.StatusNotFound)
	w.asAdmin(http.MethodGet, "/volumes?sort=bogus&cluster_name=other", "", http.StatusBadRequest)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3783-L3795
func TestAdministratorMarkersNameAnyProjectWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	volume := w.create(`"size":1`)
	snapshot := w.post("/snapshots", `{"snapshot":{"volume_id":"`+volume+`"}}`)["snapshot"].(map[string]any)["id"].(string)
	backup := w.post("/backups", `{"backup":{"volume_id":"`+volume+`"}}`)["backup"].(map[string]any)["id"].(string)

	w.asAdmin(http.MethodGet, "/snapshots?marker="+snapshot, "", http.StatusOK)
	w.asAdmin(http.MethodGet, "/backups?marker="+backup, "", http.StatusOK)
}
