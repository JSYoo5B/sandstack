package identity

import (
	"testing"

	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ResourceBase._parse_timestamp tries ISO first, then HTTP dates, then digit-only
// epoch seconds. In particular, ASCII "2099" means a year, not epoch seconds.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/EC2_S3_Resource.py#L58-L95
func TestSignedTimestampUsesNativeISOFormsAndDecimalEpochs(t *testing.T) {
	tests := []struct {
		name, timestamp string
		allowed         bool
	}{
		{"year precedes epoch", "2099", true},
		{"nonpadded date", "2099-1-2", true},
		{"compact date", "20990102", true},
		{"hour only", "2099-01-02T03", true},
		{"compact clock", "20990102T030405Z", true},
		{"short offset", "2099-01-02T04:04:05+01", true},
		{"compact offset", "2099-01-02T04:04:05+0100", true},
		{"fullwidth epoch", "４１０２４４４８００", true},
		{"Arabic decimal epoch", "٤١٠٢٤٤٤٨٠٠", true},
		{"mixed decimal epoch", "4１０２４４４８００", true},
		{"fullwidth short digits remain epoch", "２０９９", false},
		{"superscript is not an integer", "²", false},
		{"positive sign is not digit only", "+4102444800", false},
		{"negative sign is not digit only", "-4102444800", false},
		{"underscore is not digit only", "4_102_444_800", false},
		{"out of range epoch", "99999999999999999999999999999999", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, protocol := range []string{"EC2", "S3"} {
				t.Run(protocol, func(t *testing.T) {
					f := newEC2AuthFixture(t)
					var request ec2sign.Object
					if protocol == "EC2" {
						request = ec2SignedRequest(test.timestamp)
					} else {
						request = s3LegacyRequest([]byte("GET\n\n\n"+test.timestamp+"\n/bucket/key"), ec2TestSecret)
					}
					var err error
					if protocol == "EC2" {
						_, err = f.exchange(request)
					} else {
						_, err = f.s3Exchange(request)
					}
					if test.allowed {
						require.NoError(t, err)
					} else {
						assert.ErrorIs(t, err, ErrInvalidCredentials)
					}
				})
			}
		})
	}
}

func TestSignedTimestampDistinguishesUTCAndTTLOverflowFromInvalidDates(t *testing.T) {
	for _, timestamp := range []string{
		"0001-01-01T00:00:00+01",
		"9999-12-31T23:00:00-01",
		"9999-12-31T23:59:00Z",
		"Fri, 31 Dec 9999 23:00:00 -0100",
		"Fri, 31 Dec 9999 23:59:00 GMT",
	} {
		t.Run(timestamp, func(t *testing.T) {
			f := newEC2AuthFixture(t)
			_, err := f.exchange(ec2SignedRequest(timestamp))
			assert.ErrorIs(t, err, ErrUnexpected)
			_, err = f.s3Exchange(s3LegacyRequest([]byte("GET\n\n\n"+timestamp+"\n/bucket/key"), ec2TestSecret))
			assert.ErrorIs(t, err, ErrUnexpected)
		})
	}
	f := newEC2AuthFixture(t)
	_, err := f.exchange(ec2SignedRequest("9999-12-31T23:44:59Z"))
	require.NoError(t, err, "a future timestamp is valid when its TTL remains within Python's date range")
	_, err = f.exchange(ec2SignedRequest("0001-01-01T00:00:00Z"))
	assert.ErrorIs(t, err, ErrInvalidCredentials, "valid ancient UTC dates expire rather than overflow")
}

func signedEpochDigits(zero rune) string {
	digits := []rune("4070908800")
	for i, digit := range digits {
		digits[i] = zero + digit - '0'
	}
	return string(digits)
}

func TestSignedTimestampUsesPinnedUnicode16DecimalEpochs(t *testing.T) {
	for _, test := range []struct {
		name    string
		zero    rune
		allowed bool
	}{
		{"Garay", 0x10d40, true},
		{"Sunuwar", 0x11bf0, true},
		{"Ol Onal", 0x1e5f1, true},
		{"Tolong Siki is newer than native Unicode16", 0x11de0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			timestamp := signedEpochDigits(test.zero)
			for _, protocol := range []string{"EC2", "S3"} {
				t.Run(protocol, func(t *testing.T) {
					f := newEC2AuthFixture(t)
					var err error
					if protocol == "EC2" {
						_, err = f.exchange(ec2SignedRequest(timestamp))
					} else {
						_, err = f.s3Exchange(s3LegacyRequest([]byte("GET\n\n\n"+timestamp+"\n/bucket/key"), ec2TestSecret))
					}
					if test.allowed {
						require.NoError(t, err)
					} else {
						assert.ErrorIs(t, err, ErrInvalidCredentials)
					}
				})
			}
		})
	}
}
