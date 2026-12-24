package dns_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/domain/dns"
)

func TestZoneSOAEscapesTheMailboxAndNamesTheFirstServer(t *testing.T) {
	zone := dns.Zone{
		Email: "dns.admin@example.com", Serial: 1700000000,
		Refresh: 3550, Retry: 600, Expire: 86400, Minimum: 3600,
	}

	data := zone.SOA([]dns.NameServer{
		{Hostname: "ns2.example.org.", Priority: 2},
		{Hostname: "ns1.example.org.", Priority: 1},
	})

	assert.Equal(t, `ns1.example.org. dns\.admin.example.com. 1700000000 3550 600 86400 3600`, data)
}

func TestZoneRecoversFromAFailedChange(t *testing.T) {
	zone := dns.Zone{Status: dns.StatusActive, Action: dns.ActionNone}
	zone.Begin(dns.ActionUpdate, true)

	zone.Finish(false)
	assert.Equal(t, dns.StatusError, zone.Status)
	assert.Equal(t, dns.ActionUpdate, zone.Action)

	zone.Finish(true)
	assert.Equal(t, dns.StatusActive, zone.Status)
	assert.Equal(t, dns.ActionNone, zone.Action)
}

func TestRecordSetReportsItsRecordsTogether(t *testing.T) {
	active := dns.Record{Status: dns.StatusActive, Action: dns.ActionNone}
	created := dns.Record{Status: dns.StatusPending, Action: dns.ActionCreate}
	failed := dns.Record{Status: dns.StatusError, Action: dns.ActionCreate}
	for name, test := range map[string]struct {
		records []dns.Record
		status  dns.Status
		action  dns.Action
	}{
		"no records":     {nil, dns.StatusActive, dns.ActionNone},
		"settled":        {[]dns.Record{active, active}, dns.StatusActive, dns.ActionNone},
		"all created":    {[]dns.Record{created, created}, dns.StatusPending, dns.ActionCreate},
		"mixed":          {[]dns.Record{active, created}, dns.StatusPending, dns.ActionUpdate},
		"error is worst": {[]dns.Record{created, failed}, dns.StatusError, dns.ActionCreate},
	} {
		t.Run(name, func(t *testing.T) {
			set := dns.RecordSet{Records: test.records}

			assert.Equal(t, test.status, set.Status())
			assert.Equal(t, test.action, set.Action())
		})
	}
}
