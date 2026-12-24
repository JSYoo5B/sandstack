package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	dnsImports  = "/zones/tasks/imports"
	dnsExports  = "/zones/tasks/exports"
	dnsZoneFile = `$ORIGIN example.com.
$TTL 600
@ IN SOA ns1.example.org. first\.last.example.com. 2024010101 3600 900 604800 86400
@ IN NS ns1.elsewhere.example.
www 60 IN A 192.0.2.1
www 60 IN A 192.0.2.2
txt IN TXT "kept; as is"
`
)

func (w dnsWire) importZone(file string) (map[string]any, http.Header) {
	w.t.Helper()
	return w.send(http.MethodPost, dnsImports, file, http.StatusAccepted, "Content-Type", "text/dns")
}

func TestDNSImportCreatesAZoneThatExportsAgainWire(t *testing.T) {
	w := newDNSWire(t)

	pending, headers := w.importZone(dnsZoneFile)
	finished, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)
	require.Equal(t, "COMPLETE", finished["status"], "%v", finished["message"])
	zonePath := "/zones/" + finished["zone_id"].(string)
	zone, _ := w.send(http.MethodGet, zonePath, "", http.StatusOK)
	accepted, _ := w.send(http.MethodPost, zonePath+"/tasks/export", "", http.StatusAccepted)
	exportPath := dnsExports + "/" + accepted["id"].(string)
	exported, _ := w.send(http.MethodGet, exportPath, "", http.StatusOK)
	status, fileHeaders, file := request(t, w.instance, http.MethodGet, dnsPath+exportPath+"/export", "",
		map[string]string{"X-Auth-Token": w.token, "Accept": "text/dns"})
	unacceptable, _, _ := request(t, w.instance, http.MethodGet, dnsPath+exportPath+"/export", "",
		map[string]string{"X-Auth-Token": w.token, "Accept": "application/json"})

	assert.Equal(t, "PENDING", pending["status"])
	assert.Nil(t, pending["zone_id"])
	assert.EqualValues(t, 1, pending["version"])
	assert.Equal(t, w.instance.URL+dnsPath+dnsImports+"/"+pending["id"].(string), headers.Get("Location"))
	assert.Equal(t, "example.com. imported", finished["message"])
	assert.Equal(t, w.instance.URL+dnsPath+zonePath, finished["links"].(map[string]any)["zone"])
	assert.Equal(t, "ACTIVE", zone["status"])
	assert.Equal(t, "first.last@example.com", zone["email"])
	assert.EqualValues(t, 600, zone["ttl"])
	assert.EqualValues(t, 2024010101, zone["serial"])
	assert.Equal(t, "PENDING", accepted["status"])
	assert.NotContains(t, accepted["links"], "export")
	assert.Equal(t, "COMPLETE", exported["status"])
	assert.Equal(t, "designate://v2"+exportPath+"/export", exported["location"])
	assert.Equal(t, w.instance.URL+dnsPath+exportPath+"/export", exported["links"].(map[string]any)["export"])
	require.Equal(t, http.StatusOK, status, "%s", file)
	assert.Equal(t, "text/dns; charset=UTF-8", fileHeaders.Get("Content-Type"))
	assert.Regexp(t, `^\$ORIGIN example\.com\.\n\$TTL 600\n\n`+
		`example\.com\.  IN SOA ns1\.example\.org\. first\\\.last\.example\.com\. 2024010101 35\d\d 900 604800 3600\n`+
		`example\.com\.  IN NS ns1\.example\.org\.\n`+
		`txt\.example\.com\. 600 IN TXT "kept; as is"\n`+
		`www\.example\.com\. 60 IN A 192\.0\.2\.1\nwww\.example\.com\. 60 IN A 192\.0\.2\.2\n\n\n$`, string(file))
	assert.Equal(t, http.StatusNotAcceptable, unacceptable)

	w.send(http.MethodDelete, zonePath, "", http.StatusAccepted)
	again, _ := w.importZone(string(file))
	repeated, _ := w.send(http.MethodGet, dnsImports+"/"+again["id"].(string), "", http.StatusOK)
	assert.Equal(t, "COMPLETE", repeated["status"], "%v", repeated["message"])
}

func TestDNSImportFailuresWire(t *testing.T) {
	w := newDNSWire(t)
	w.createZone("taken.example.")
	const soa = " 60 IN SOA ns1.example.org. a.example.com. 1 1 1 1 1\n"

	for name, test := range map[string]struct{ file, want string }{
		"no origin": {"www 60 IN A 192.0.2.1\n",
			"The $ORIGIN statement is required and must be the first statement in the zonefile."},
		"malformed": {"$ORIGIN example.com.\n@ 60 IN NOPE x\n", "Malformed zonefile."},
		"no SOA":    {"$ORIGIN example.com.\nwww 60 IN A 192.0.2.1\n", "An SOA record is required."},
		"duplicate": {"$ORIGIN taken.example.\n@" + soa, "Duplicate zone."},
		"one label": {"$ORIGIN example.\n@" + soa, "An undefined error occurred. More than one label is required"},
	} {
		t.Run(name, func(t *testing.T) {
			pending, _ := w.importZone(test.file)
			failed, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)

			assert.Equal(t, "ERROR", failed["status"])
			assert.Equal(t, test.want, failed["message"])
			assert.Nil(t, failed["zone_id"])
		})
	}
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)
	assert.Len(t, zones["zones"], 1)
}

func TestDNSImportAcceptsJSONWire(t *testing.T) {
	w := newDNSWire(t)
	const file = `"$ORIGIN example.com.\n@ 60 IN SOA ns1.example.org. a.example.com. 1 1 1 1 1\n"`

	pending, _ := w.send(http.MethodPost, dnsImports,
		`{"zonefile":`+file+`,"attributes":{"tier":"gold"}}`, http.StatusAccepted)
	imported, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)
	zone, _ := w.send(http.MethodGet, "/zones/"+imported["zone_id"].(string), "", http.StatusOK)
	missing, _ := w.send(http.MethodPost, dnsImports, `{}`, http.StatusBadRequest)
	broken, _ := w.send(http.MethodPost, dnsImports, `{`, http.StatusBadRequest)
	other, _ := w.send(http.MethodPost, dnsImports, `x`, http.StatusUnsupportedMediaType, "Content-Type", "text/plain")

	assert.Equal(t, map[string]any{"tier": "gold"}, zone["attributes"])
	assert.Equal(t, `The "zonefile" field is required when using application/json content type`, missing["message"])
	assert.Equal(t, "Invalid JSON body", broken["message"])
	assert.Equal(t, "Content-type must be text/dns or application/json", other["message"])
}

func TestDNSHeldTasksWaitForTheirControlsWire(t *testing.T) {
	w := newDNSWire(t)
	zonePath := "/zones/" + w.createZone("example.net.")
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))

	pending, _ := w.importZone(dnsZoneFile)
	importPath := dnsImports + "/" + pending["id"].(string)
	held, _ := w.send(http.MethodGet, importPath, "", http.StatusOK)
	accepted, _ := w.send(http.MethodPost, zonePath+"/tasks/export", "", http.StatusAccepted)
	exportPath := dnsExports + "/" + accepted["id"].(string)
	early, _ := w.send(http.MethodGet, exportPath+"/export", "", http.StatusBadRequest, "Accept", "*/*")

	importControl := "/imports/" + pending["id"].(string) + "/complete"
	exportControl := "/exports/" + accepted["id"].(string) + "/complete"
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, importControl))
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, exportControl))
	imported, _ := w.send(http.MethodGet, importPath, "", http.StatusOK)
	exported, _ := w.send(http.MethodGet, exportPath, "", http.StatusOK)
	zone, _ := w.send(http.MethodGet, "/zones/"+imported["zone_id"].(string), "", http.StatusOK)

	assert.Equal(t, "PENDING", held["status"])
	assert.Equal(t, "Zone can not be exported synchronously", early["message"])
	assert.Equal(t, "COMPLETE", imported["status"])
	assert.Equal(t, "COMPLETE", exported["status"])
	assert.Equal(t, "PENDING", zone["status"])
	assert.Equal(t, http.StatusConflict, w.control(http.MethodPut, importControl))
	assert.Equal(t, http.StatusNotFound, w.control(http.MethodPut, "/imports/"+accepted["id"].(string)+"/complete"))
}

func TestDNSTasksBelongToTheirProjectWire(t *testing.T) {
	owner, other, _ := newDNSPair(t)
	created, _ := owner.importZone(dnsZoneFile)
	path := dnsImports + "/" + created["id"].(string)

	own, _ := owner.send(http.MethodGet, dnsImports+"?status=COMPLETE", "", http.StatusOK)
	foreign, _ := other.send(http.MethodGet, dnsImports, "", http.StatusOK)
	missing, _ := other.send(http.MethodGet, path, "", http.StatusNotFound)
	other.send(http.MethodDelete, path, "", http.StatusNotFound)
	owner.send(http.MethodDelete, path, "", http.StatusNoContent)

	assert.Len(t, own["imports"], 1)
	assert.Equal(t, map[string]any{"total_count": 1.0}, own["metadata"])
	assert.Empty(t, foreign["imports"])
	assert.Equal(t, "zone_import_not_found", missing["type"])
}

func TestDNSExportObeysItsQuotaWire(t *testing.T) {
	w := newDNSWire(t)
	zone, _ := w.send(http.MethodGet, "/zones/"+w.createZone("example.com."), "", http.StatusOK)
	w.admin().send(http.MethodPatch, "/quotas/"+zone["project_id"].(string), `{"api_export_size":1}`,
		http.StatusOK, "X-Auth-All-Projects", "true")

	refused, _ := w.send(http.MethodPost, "/zones/"+zone["id"].(string)+"/tasks/export", "",
		http.StatusRequestEntityTooLarge)

	assert.Equal(t, "Quota exceeded for api_export_size.", refused["message"])
}

func TestDNSImportOverQuotaLeavesNothingWire(t *testing.T) {
	w := newDNSWire(t)
	probe, _ := w.send(http.MethodGet, "/zones/"+w.createZone("example.net."), "", http.StatusOK)
	w.admin().send(http.MethodPatch, "/quotas/"+probe["project_id"].(string), `{"zone_recordsets":3}`,
		http.StatusOK, "X-Auth-All-Projects", "true")

	pending, _ := w.importZone(dnsZoneFile)
	failed, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)
	sets, _ := w.send(http.MethodGet, "/recordsets", "", http.StatusOK)

	assert.Equal(t, "Quota exceeded during zone import.", failed["message"])
	assert.Len(t, zones["zones"], 1)
	assert.Len(t, sets["recordsets"], 2)
}
