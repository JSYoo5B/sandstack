package server_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudAcceptsSignedEC2YearTimestamp(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	opts := ec2ExchangeOptions(f.credential, "2", time.Now().UTC())
	opts.Params["Timestamp"] = "2099"
	result := ec2tokens.Create(t.Context(), f.admin, opts)
	require.NoError(t, result.Err)
	id, err := result.ExtractTokenID()
	require.NoError(t, err)
	require.NotEmpty(t, id)
	assert.Equal(t, id, result.Header.Get("X-Subject-Token"))
}

func TestGophercloudAcceptsSignedS3YearTimestamp(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	opts := s3LegacyOptions(f.credential, "GET\n\n\n2099\n/bucket")
	result := ec2tokens.ValidateS3Token(t.Context(), f.admin, opts)
	require.NoError(t, result.Err)
	id, err := result.ExtractTokenID()
	require.NoError(t, err)
	assert.Empty(t, id)
	assert.Empty(t, result.Header.Values("X-Subject-Token"))
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249
// api/_shared/EC2_S3_Resource.py parses ISO dates before decimal epoch seconds.
// Both exchanges verify the signature before applying the shared timestamp TTL.
func TestIdentitySignedTimestampNativeFormatsAndFailures(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	for _, test := range []struct {
		name, timestamp string
		status          int
	}{
		{"nonpadded date", "2099-1-2", http.StatusOK},
		{"compact date", "20990102", http.StatusOK},
		{"hour precision", "2099-01-02T03", http.StatusOK},
		{"hour offset", "2099-01-02T03:04:05+01", http.StatusOK},
		{"fullwidth decimal epoch", "４１０２４４４８００", http.StatusOK},
		{"Arabic decimal epoch", "٤١٠٢٤٤٤٨٠٠", http.StatusOK},
		{"UTC underflow", "0001-01-01T00:00:00+01", http.StatusInternalServerError},
		{"UTC overflow", "9999-12-31T23:59:59-01", http.StatusInternalServerError},
		{"TTL overflow", "9999-12-31T23:59:00Z", http.StatusInternalServerError},
		{"invalid date", "2099-02-30", http.StatusUnauthorized},
		{"signed epoch", "+4102444800", http.StatusUnauthorized},
		{"underscored epoch", "4_102_444_800", http.StatusUnauthorized},
		{"superscript epoch", "⁴¹⁰²⁴⁴⁴⁸⁰⁰", http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			ec2Opts := ec2ExchangeOptions(f.credential, "2", time.Now().UTC())
			ec2Opts.Params["Timestamp"] = test.timestamp
			ec2Proof := ec2SignedCredentials(t, ec2Opts)
			s3Opts := s3LegacyOptions(f.credential, "GET\n\n\n"+test.timestamp+"\n/bucket")
			for _, exchange := range []struct {
				path    string
				proof   map[string]any
				subject bool
			}{
				{ec2TokenExchangePath, ec2Proof, true},
				{s3TokenExchangePath, s3SignedCredentials(t, s3Opts), false},
			} {
				status, headers, body := request(t, f.instance, http.MethodPost, exchange.path,
					ec2JSON(t, map[string]any{"credentials": exchange.proof}),
					map[string]string{"X-Auth-Token": f.admin.TokenID})
				require.Equal(t, test.status, status, "%s: %s", exchange.path, body)
				if status == http.StatusOK {
					if exchange.subject {
						assert.NotEmpty(t, headers.Get("X-Subject-Token"))
					} else {
						assert.Empty(t, headers.Values("X-Subject-Token"))
					}
					var response struct {
						Token struct {
							User struct {
								ID string `json:"id"`
							} `json:"user"`
							Project struct {
								ID string `json:"id"`
							} `json:"project"`
						} `json:"token"`
					}
					require.NoError(t, json.Unmarshal(body, &response))
					assert.Equal(t, f.credential.UserID, response.Token.User.ID)
					assert.Equal(t, f.credential.TenantID, response.Token.Project.ID)
				} else {
					assert.Empty(t, headers.Values("X-Subject-Token"))
					if status == http.StatusUnauthorized {
						assertEC2ExchangeError(t, status, body, status, "The request you have made requires authentication.")
					}
				}
			}
		})
	}
}

func TestGophercloudSignedTimestampUsesPythonUnicode16Digits(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	encodeEpoch := func(zero rune) string {
		digits := []rune("4070908800") // 2099-01-01T00:00:00Z.
		for index, digit := range digits {
			digits[index] = zero + digit - '0'
		}
		return string(digits)
	}
	for _, test := range []struct {
		name     string
		zero     rune
		accepted bool
	}{
		{"Garay Unicode16", '\U00010D40', true},
		{"Myanmar Eastern Pwo Karen Unicode16", '\U000116DA', true},
		{"Tolong Siki Unicode17", '\U00011DE0', false},
	} {
		t.Run(test.name, func(t *testing.T) {
			timestamp := encodeEpoch(test.zero)
			ec2Opts := ec2ExchangeOptions(f.credential, "2", time.Now().UTC())
			ec2Opts.Params["Timestamp"] = timestamp
			s3Opts := s3LegacyOptions(f.credential, "GET\n\n\n"+timestamp+"\n/bucket")
			for _, exchange := range []struct {
				name     string
				validate func() tokens.CreateResult
				subject  bool
			}{
				{"EC2", func() tokens.CreateResult {
					return ec2tokens.Create(t.Context(), f.admin, ec2Opts)
				}, true},
				{"S3", func() tokens.CreateResult {
					return ec2tokens.ValidateS3Token(t.Context(), f.admin, s3Opts)
				}, false},
			} {
				t.Run(exchange.name, func(t *testing.T) {
					result := exchange.validate()
					if !test.accepted {
						require.Error(t, result.Err)
						assert.True(t, gophercloud.ResponseCodeIs(result.Err, http.StatusUnauthorized), "%v", result.Err)
						assert.Empty(t, result.Header.Values("X-Subject-Token"))
						return
					}
					require.NoError(t, result.Err)
					id, err := result.ExtractTokenID()
					require.NoError(t, err)
					if exchange.subject {
						assert.NotEmpty(t, id)
					} else {
						assert.Empty(t, id)
						assert.Empty(t, result.Header.Values("X-Subject-Token"))
					}
					user, err := result.ExtractUser()
					require.NoError(t, err)
					assert.Equal(t, f.credential.UserID, user.ID)
					project, err := result.ExtractProject()
					require.NoError(t, err)
					assert.Equal(t, f.credential.TenantID, project.ID)
				})
			}
		})
	}
}
