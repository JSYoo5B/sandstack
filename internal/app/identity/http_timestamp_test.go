package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CPython's email parser and oslo UTC normalization define the shared HTTP-date
// fallback, including fixed US zones and the legacy clock/year spellings.
// https://github.com/python/cpython/blob/v3.14.10/Lib/email/_parseaddr.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/EC2_S3_Resource.py#L58-L95
func TestSignedHTTPDateUsesNativeClockYearAndTimezoneSemantics(t *testing.T) {
	tests := []struct {
		name, timestamp string
		expected        error
	}{
		{"PST normalizes to the frozen UTC clock", "Sun, 30 Aug 2015 04:36:00 PST", nil},
		{"ctime", "Sun Aug 30 12:36:00 2015", nil},
		{"no timezone", "Sun, 30 Aug 2015 12:36:00", nil},
		{"dot clock", "Sun, 30 Aug 2015 12.36.00 GMT", nil},
		{"two digit year", "Sun, 30 Aug 15 12:36:00 GMT", nil},
		{"future two digit year", "Sun, 30 Aug 68 12:36:00 GMT", nil},
		{"fractional second dot is invalid", "Sun, 30 Aug 2015 12:36:00.1 GMT", ErrInvalidCredentials},
		{"fractional second comma is invalid", "Sun, 30 Aug 2015 12:36:00,1 GMT", ErrInvalidCredentials},
		{"timezone must be less than a day", "Sun, 30 Aug 2015 12:36:00 -2400", ErrInvalidCredentials},
		{"four digit low year follows source pivot", "Mon, 01 Jan 0001 00:00:00 +0100", ErrInvalidCredentials},
		{"UTC normalization overflow", "Fri, 31 Dec 9999 23:00:00 -0100", ErrUnexpected},
		{"TTL arithmetic overflow", "Fri, 31 Dec 9999 23:59:00 GMT", ErrUnexpected},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, protocol := range []string{"EC2", "S3"} {
				t.Run(protocol, func(t *testing.T) {
					f := newEC2AuthFixture(t)
					var err error
					if protocol == "EC2" {
						_, err = f.exchange(ec2SignedRequest(test.timestamp))
					} else {
						_, err = f.s3Exchange(s3LegacyRequest([]byte("GET\n\n\n"+test.timestamp+"\n/bucket/key"), ec2TestSecret))
					}
					if test.expected == nil {
						require.NoError(t, err)
					} else {
						assert.ErrorIs(t, err, test.expected)
					}
				})
			}
		})
	}
}
