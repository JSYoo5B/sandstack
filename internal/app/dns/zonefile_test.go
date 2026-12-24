package dns

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const zoneFileWithEveryType = `; comment first
$TTL 1h30m
$ORIGIN example.com.
@ 300 IN SOA ns1 first\.last ( 2024010101 ; serial
        1h 15m
        1w 1d )
  IN NS ns.other.example.
www 60 IN A 192.0.2.1
    A 192.0.2.1
WWW IN 30 A 192.0.2.2
    AAAA 2001:DB8:0:0::1
txt TXT "a;b" plain "q\"x\200"
mail MX 010 mx
_sip._tcp SRV 0 5 5060 sip.example.net.
caa CAA 0 issue "ca.example.net"
naptr NAPTR 100 10 "S" "SIP+D2U" "" _sip._udp
fp SSHFP 1 1 0123456789ABCDEF01234567 89abcdef01234567
tlsa TLSA 3 1 1 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
outside.example.net. A 192.0.2.9
$ORIGIN sub.example.com.
host 0 CNAME @
sub.example.com. NS ns
`

// The expected values are what dnspython 2.9.2 reads from the same file.
func TestZoneFileReadsRecordsAsDnspythonDoes(t *testing.T) {
	type entry struct {
		ttl  int64
		data []string
	}

	zone, sets, err := readZoneFile(zoneFileWithEveryType)

	require.NoError(t, err)
	assert.Equal(t, "example.com.", zone.Name)
	assert.Equal(t, "first.last@example.com", zone.Email)
	assert.Equal(t, []int64{300, 2024010101, 900, 604800}, []int64{zone.TTL, zone.Serial, zone.Retry, zone.Expire})
	read := make(map[string]entry)
	for _, set := range sets {
		var found entry
		if set.TTL != nil {
			found.ttl = *set.TTL
		}
		for _, record := range set.Records {
			found.data = append(found.data, record.Data)
		}
		read[set.Name+" "+set.Type] = found
	}
	assert.Equal(t, map[string]entry{
		"www.example.com. A":         {30, []string{"192.0.2.1", "192.0.2.2"}},
		"www.example.com. AAAA":      {5400, []string{"2001:db8::1"}},
		"txt.example.com. TXT":       {5400, []string{`"a;b" "plain" "q\"x\200"`}},
		"mail.example.com. MX":       {5400, []string{"10 mx.example.com."}},
		"_sip._tcp.example.com. SRV": {5400, []string{"0 5 5060 sip.example.net."}},
		"caa.example.com. CAA":       {5400, []string{`0 issue "ca.example.net"`}},
		"naptr.example.com. NAPTR":   {5400, []string{`100 10 "S" "SIP+D2U" "" _sip._udp.example.com.`}},
		"fp.example.com. SSHFP":      {5400, []string{"1 1 0123456789abcdef0123456789abcdef01234567"}},
		"tlsa.example.com. TLSA":     {5400, []string{"3 1 1 " + strings.Repeat("0123456789abcdef", 4)}},
		"host.sub.example.com. CNAME": {
			0, []string{"sub.example.com."},
		},
		"sub.example.com. NS": {5400, []string{"ns.sub.example.com."}},
	}, read)
}

func TestZoneFileTakesMissingTTLs(t *testing.T) {
	const origin = "$ORIGIN example.com.\n"
	for name, test := range map[string]struct {
		file string
		want int64
	}{
		"stated before": {origin + "@ 300 SOA a b 1 1 1 1 60\nwww A 192.0.2.1\n", 300},
		"SOA minimum":   {origin + "@ SOA a b 1 1 1 1 60\nwww A 192.0.2.1\n", 60},
		"$TTL":          {origin + "$TTL 90\n@ 300 SOA a b 1 1 1 1 60\nwww A 192.0.2.1\n", 90},
	} {
		t.Run(name, func(t *testing.T) {
			_, sets, err := readZoneFile(test.file)

			require.NoError(t, err)
			require.Len(t, sets, 1)
			require.NotNil(t, sets[0].TTL)
			assert.Equal(t, test.want, *sets[0].TTL)
		})
	}
}

func TestZoneFilePrintsAnEmbeddedIPv4Address(t *testing.T) {
	_, sets, err := readZoneFile("$ORIGIN example.com.\r@ 1 SOA a b 1 1 1 1 1\rwww AAAA ::192.0.2.1\r")

	require.NoError(t, err)
	require.Len(t, sets, 1)
	assert.Equal(t, "::192.0.2.1", sets[0].Records[0].Data)
}

func TestZoneFileFailures(t *testing.T) {
	const origin = "$ORIGIN example.com.\n"
	for name, test := range map[string]struct {
		file string
		want string
	}{
		"no origin":       {"www A 192.0.2.1\n", errUnknownOrigin.Error()},
		"relative origin": {"$ORIGIN example.com\n", errUnknownOrigin.Error()},
		"empty":           {"", errMissingSOA.Error()},
		"no SOA":          {origin + "www 1 A 192.0.2.1\n", errMissingSOA.Error()},
		"short SOA":       {origin + "@ 1 SOA a b 1 1 1 1\n", errMalformed.Error()},
		"bad address":     {origin + "x 1 A 192.0.2.256\n", errMalformed.Error()},
		"include":         {origin + "$INCLUDE /etc/hosts\n", errMalformed.Error()},
		"open string":     {origin + "w 1 TXT \"a\nb\"\n", errMalformed.Error()},
		"open list":       {origin + "w 1 TXT (a\n", errMalformed.Error()},
		"no owner":        {origin + " 1 TXT a\n", errMalformed.Error()},
		"other class":     {origin + "w 1 CH TXT a\n", errMalformed.Error()},
		"no TTL":          {origin + "www A 192.0.2.1\n", errMalformed.Error()},
		"origin and more": {"$ORIGIN example.com x\n", errUnknownOrigin.Error()},
		"other SOA":       {origin + "sub 1 SOA a b 1 1 1 1 1\n", "add() has non-origin SOA"},
		"CNAME second": {
			origin + "w 1 A 192.0.2.1\nw CNAME x\n", "CNAME rdataset is not compatible with a regular data node",
		},
		"CNAME first": {
			origin + "w 1 CNAME a\nw A 192.0.2.1\n", "rdataset type is not compatible with a CNAME node",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := readZoneFile(test.file)

			assert.EqualError(t, err, test.want)
		})
	}
}
