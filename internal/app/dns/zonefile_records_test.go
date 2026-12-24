package dns

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const smallZone = "$ORIGIN example.com.\n@ 300 SOA a b 1 1 1 1 60\n"

func TestZoneFileReadsCertificatesAndServiceBindings(t *testing.T) {
	// The expected values are what dnspython 2.9.2 prints.
	for data, want := range map[string]string{
		"CERT 1 2 3 AQID BA==":          "PKIX 2 DSA AQIDBA==",
		"CERT PKIX 010 rsasha256 AQID":  "PKIX 10 RSASHA256 AQID",
		"CERT 999 1 200 AQID":           "999 1 200 AQID",
		`CERT "PKIX" 1 "8" AQID`:        "PKIX 1 RSASHA256 AQID",
		"CERT 1 1 0 AR==":               "PKIX 1 0 AQ==",
		"CERT PKIX 1 mldsa44 AQID":      "PKIX 1 MLDSA44 AQID",
		"SVCB 1 .":                      "1 .",
		"SVCB 0 other":                  "0 other.example.com.",
		`HTTPS 1 . alpn="h2"port=80`:    `1 . alpn="h2" port="80"`,
		`HTTPS 1 . key667=""`:           "1 . key667",
		`HTTPS 1 . key667=hello\210qoo`: `1 . key667="hello\210qoo"`,
		`HTTPS 1 . key667="hello you"`:  `1 . key667="hello you"`,
		`HTTPS 1 . key3=\000\080`:       `1 . port="80"`,
		`HTTPS 1 . key1=\002h2`:         `1 . alpn="h2"`,
		"HTTPS 1 . ohttp docpath":       "1 . ohttp docpath",
		"HTTPS 1 . docpath=a,b":         `1 . docpath="a,b"`,
		`HTTPS 1 . alpn=a\b`:            `1 . alpn="ab"`,
		"HTTPS 1 . ech=AAQBAgME":        `1 . ech="AAQBAgME"`,

		"CERT PKIX 1 8 AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKis=": "PKIX 1 RSASHA256 " +
			"AAECAwQFBgcICQoLDA0ODxAREhMUFRYX GBkaGxwdHh8gISIjJCUmJygpKis=",
		"SVCB 1 . port=8443 alpn=h2,h3 no-default-alpn": `1 . alpn="h2,h3" no-default-alpn port="8443"`,
		"SVCB 1 . ipv6hint=2001:DB8:0:0::1,::1.2.3.4 ipv4hint=192.0.2.1,192.0.2.2": `1 . ` +
			`ipv4hint="192.0.2.1,192.0.2.2" ipv6hint="2001:db8::1,::1.2.3.4"`,
		"HTTPS 1 svc.example.net. mandatory=port,alpn alpn=h2 port=0443": `1 svc.example.net. ` +
			`mandatory="alpn,port" alpn="h2" port="443"`,
		`HTTPS 1 . no-default-alpn="" alpn=h2`:      `1 . alpn="h2" no-default-alpn`,
		`HTTPS 1 . alpn=f\\\092oo\092,bar,h2`:       `1 . alpn="f\\\\oo\\,bar,h2"`,
		`HTTPS 1 . dohpath=/dns-query{?dns}`:        `1 . dohpath="/dns-query{?dns}"`,
		`HTTPS 1 . key0=\000\001 alpn=caf\195\169`:  `1 . mandatory="alpn" alpn="caf\195\169"`,
		`HTTPS 1 . key4=\001\002\003\004 key7=\200`: `1 . ipv4hint="1.2.3.4" dohpath="\200"`,
	} {
		t.Run(data, func(t *testing.T) {
			_, sets, err := readZoneFile(smallZone + "w " + data + "\n")

			require.NoError(t, err)
			require.Len(t, sets, 1)
			require.Len(t, sets[0].Records, 1)
			assert.Equal(t, want, sets[0].Records[0].Data)
		})
	}
}

func TestZoneFileRefusesCertificatesAndServiceBindings(t *testing.T) {
	// dnspython 2.9.2 raises a SyntaxError for each of them.
	for _, data := range []string{
		"CERT pkix 1 8 AQID", "CERT PKIX 1 8", "CERT PKIX 1 8 AQI", `CERT PKIX 1 8 "AQID"`, "CERT 1 1 +8 AQID",
		"CERT 65536 1 8 AQID", "CERT PKIX 1 8 AQ==AQ==", "CERT PKIX 1 8 AQID=",
		"SVCB 0 other port=1", "HTTPS 65536 .", "HTTPS 1 . mandatory=port alpn=h2",
		"HTTPS 1 . mandatory=alpn,alpn alpn=h2", "HTTPS 1 . no-default-alpn", "HTTPS 1 . no-default-alpn=x alpn=h2",
		"HTTPS 1 . port", "HTTPS 1 . port=", "HTTPS 1 . port= 80", `HTTPS 1 . port= "80"`, "HTTPS 1 . port=65536",
		`HTTPS 1 . port="80" port=80`, `HTTPS 1 . port="80"x=1`, "HTTPS 1 . Port=80", "HTTPS 1 . no_default_alpn",
		"HTTPS 1 . key667=", "HTTPS 1 . key0667=x", "HTTPS 1 . key65536=x", "HTTPS 1 . key", "HTTPS 1 . key00=a",
		"HTTPS 1 . foo=x", "HTTPS 1 . =1", `HTTPS 1 . "port=1"`, `HTTPS 1 . key3=\000`,
		"HTTPS 1 . alpn=a,,b", `HTTPS 1 . alpn=a\\b`, `HTTPS 1 . alpn=\,`, "HTTPS 1 . ech=AEP+DQA/",
		"HTTPS 1 . ipv4hint=1.2.3",
	} {
		t.Run(data, func(t *testing.T) {
			_, _, err := readZoneFile(smallZone + "w " + data + "\n")

			assert.ErrorIs(t, err, errMalformed)
		})
	}
}

func TestZoneFileGeneratesRecords(t *testing.T) {
	// The expected values are what dnspython 2.9.2 reads.
	for directive, want := range map[string]string{
		"1-3/2 host$ A 192.0.2.$":               "host1 A 192.0.2.1, host3 A 192.0.2.3",
		"0-2/2 h-${10,4} 60 IN A 192.0.2.${10}": "h-0010 60 A 192.0.2.10, h-0012 60 A 192.0.2.12",
		"1-2 $ PTR h${0,3,x}.example.":          "1 PTR h001.example., 2 PTR h002.example.",
		"10-11 ${0,3,n}.a A 192.0.2.$":          "a.0.a A 192.0.2.10, b.0.a A 192.0.2.11",
		"10-11 a$ CNAME ${0,0,N}.x":             "a10 CNAME A.x.example.com., a11 CNAME B.x.example.com.",
		"1-1 $$x$ TXT a$":                       `\$x1 TXT "a1"`,
		`1-1 a$ TXT x\$y`:                       `a1 TXT "x$y"`,
		"1-2 a${-3,3} A 192.0.2.1":              "a-02 A 192.0.2.1, a-01 A 192.0.2.1",
		"1-1 a${7,2,o} A 192.0.2.1":             "a10 A 192.0.2.1",
		"1-2 same A 192.0.2.$":                  "same A 192.0.2.1 192.0.2.2",
		"1-2 same CNAME c$":                     "same CNAME c2.example.com.",
		"1-2/2/3 a$ A 192.0.2.$":                "a1 A 192.0.2.1",
		"1-2 a$.net. A 192.0.2.$":               "",
		"1-2 a$ A 192.0.2.$ TXT z":              `a1 A 192.0.2.1, a2 A 192.0.2.2, a2 TXT "z"`,
		"1-1 a$ 77 A 192.0.2.$\nq TXT z":        `a1 77 A 192.0.2.1, q 77 TXT "z"`,
	} {
		t.Run(directive, func(t *testing.T) {
			_, sets, err := readZoneFile(smallZone + "$GENERATE " + directive + "\n")

			require.NoError(t, err)
			var read []string
			for _, set := range sets {
				text := strings.TrimSuffix(set.Name, ".example.com.")
				require.NotNil(t, set.TTL)
				if *set.TTL != 300 {
					text += map[int64]string{60: " 60", 77: " 77"}[*set.TTL]
				}
				text += " " + set.Type
				for _, record := range set.Records {
					text += " " + record.Data
				}
				read = append(read, text)
			}
			assert.Equal(t, want, strings.Join(read, ", "))
		})
	}
}

func TestZoneFileRefusesGenerateDirectives(t *testing.T) {
	// dnspython 2.9.2 raises a SyntaxError for each of them.
	for _, directive := range []string{
		"1-2 a$ MX 10 m$", `1-2 a$ A "192.0.2.$"`, "1-2 a$ IN 60 A 192.0.2.$", "3-1 a$ A 192.0.2.$",
		"1 a$ A 192.0.2.$", "1-2/0 a$ A 192.0.2.$", "1-2/ a$ A 192.0.2.$", "-1-2 a A 192.0.2.$",
		"1-2 a$ A 192.0.2.$ extra", "1-2 a$ A 192.0.2.${-2}", "1-2 a${1,2,q} A 192.0.2.1",
		"1-2 a${0,300} A 192.0.2.1", "1-2 a$ SOA x", "1-2 a$ A", "1-2 a$ CH A 192.0.2.$", `1-1 "a$" A 192.0.2.$`,
		"255-256 a$ A 192.0.2.$", "10-11 a$ CNAME ${0,4,n}.x",
	} {
		t.Run(directive, func(t *testing.T) {
			_, _, err := readZoneFile(smallZone + "$GENERATE " + directive + "\n")

			assert.ErrorIs(t, err, errMalformed)
		})
	}
}
