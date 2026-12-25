package dns

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRecordDataFollowsItsType(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	for kind, test := range map[string]struct {
		accepted []string
		refused  []string
	}{
		"A":     {[]string{"192.0.2.1"}, []string{"192.0.2", "192.0.2.01", "2001:db8::1", "host.example.com."}},
		"AAAA":  {[]string{"2001:db8::1", "::ffff:192.0.2.1"}, []string{"192.0.2.1", "fe80::1%eth0"}},
		"CNAME": {[]string{"www.example.com."}, []string{"www.example.com", "-a.example.com.", "a..example.com."}},
		"MX":    {[]string{"10 mail.example.com."}, []string{"mail.example.com.", "010 mail.example.com.", "10 mail"}},
		"SRV":   {[]string{"10 5 5060 sip.example.com."}, []string{"10 5 sip.example.com.", "10 5 65536 sip.example.com."}},
		"TXT": {
			[]string{"plain", `"two words"`, `"an \" escape"`, `"` + strings.Repeat("a", 200) + `" "` + strings.Repeat("b", 200) + `"`},
			[]string{"two words", `"open`, `"a " quote"`, strings.Repeat("a", 256), `ends\`},
		},
		"SPF":   {[]string{`"v=spf1 -all"`}, []string{"v=spf1 -all"}},
		"SSHFP": {[]string{"4 2 " + digest}, []string{"5 2 " + digest, "4 2 xyz"}},
		"NAPTR": {
			[]string{`100 10 "u" "E2U+sip" "!^.*$!sip:info@example.com!" example.com.`},
			[]string{`100 10 "x" "E2U+sip" "" example.com.`, `100 10 "u" "" "!open" example.com.`},
		},
		"CAA": {
			[]string{"0 issue ca.example.net", "0 iodef mailto:security@example.com", "0 iodef https://example.com/report"},
			[]string{"256 issue ca.example.net", "0 contact example.com", "0 iodef example.com"},
		},
		"CERT": {
			[]string{"PKIX 1 RSASHA256 KR1L0GbocaIOOim1+qdHtOSrDcOsGiI2NCcxuX2/Tqc=", "PKIX 1 RSASHA256 YWJj é"},
			[]string{"PKIX 1 NONE abcd", "PKIX 1", "PKIX 1 RSASHA256 YWé"},
		},
		"TLSA":  {[]string{"3 1 1 " + digest, "3 1 0 abcd"}, []string{"3 1 1 abcd", "3 1 0 abc", "3 1 0 zz"}},
		"HTTPS": {[]string{"1 svc.example.com. alpn=h2,h3", "1 svc.example.com. port=²"}, []string{"1 svc.example.com. alpn=h9", "1 example.com. dohpath=/q{?dns}"}},
		"SVCB": {[]string{"1 svc.example.com. alpn=h2 dohpath=/q{?dns}"}, []string{"1 svc.example.com. no-default-alpn", "1 svc.example.com. port",
			"1 svc.example.com. echconfig=c2FtcGxlLmV4YW1wbGUub3JnLg=="}},
	} {
		t.Run(kind, func(t *testing.T) {
			for _, data := range test.accepted {
				assert.NoError(t, recordTypes[kind](data), "%s", data)
			}
			for _, data := range test.refused {
				assert.Error(t, recordTypes[kind](data), "%s", data)
			}
		})
	}
}

func TestDNSServerRecordsNeedAPathForHTTP(t *testing.T) {
	assert.NoError(t, checkDNSServer("1 svc.example.com. alpn=h2 dohpath=/q{?dns}"))
	assert.Error(t, checkDNSServer("1 svc.example.com. alpn=h2"))
	assert.Error(t, checkDNSServer("1 svc.example.com. port=853"))
}

func TestNamesReportTheFirstProblem(t *testing.T) {
	long := strings.Repeat("a", 64)
	for name, message := range map[string]string{
		"example.com":            "Domain example.com does not end with a dot",
		long + ".com.":           "Host " + long + " is too long",
		"a..example.com.":        "Domain a..example.com. contains an empty label",
		"-a.example.com.":        "Label -a cannot start or end with a hyphen",
		"caf\u00e9.example.com.": "Label caf\u00e9 contains characters that are not allowed",
	} {
		assert.EqualError(t, checkDomain(name), message)
	}
	assert.NoError(t, checkHost("*.example.com."))
	assert.EqualError(t, checkHost("a.*.example.com."), "Host name a.*.example.com. is invalid")
	assert.NoError(t, checkServiceName("_sip._tcp.example.com."))
	assert.EqualError(t, checkServiceName("sip.example.com."), "Host name sip.example.com. is not a SRV record")
	assert.EqualError(t, checkEmail("nobody"), "nobody is not an email")
}
