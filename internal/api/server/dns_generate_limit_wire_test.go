package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDNSImportLimitsGeneratedRecordsOfAFileWire(t *testing.T) {
	const directive = "$GENERATE 1-6000 host A 192.0.2.1\n"
	w := newDNSWire(t)

	refused, _ := w.importZone(dnsZoneFile + directive + directive)
	refusal, _ := w.send(http.MethodGet, dnsImports+"/"+refused["id"].(string), "", http.StatusOK)
	accepted, _ := w.importZone(dnsZoneFile + directive)
	finished, _ := w.send(http.MethodGet, dnsImports+"/"+accepted["id"].(string), "", http.StatusOK)

	assert.Equal(t, "ERROR", refusal["status"])
	assert.Equal(t, "Malformed zonefile.", refusal["message"])
	assert.Equal(t, "COMPLETE", finished["status"], "%v", finished["message"])
}
