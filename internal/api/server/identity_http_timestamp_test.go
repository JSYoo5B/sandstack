package server_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func httpDateEC2Options(credential *ec2credentials.Credential, timestamp string) *ec2tokens.AuthOptions {
	opts := ec2ExchangeOptions(credential, "2", time.Now().UTC())
	opts.Params["Timestamp"] = timestamp
	query := url.Values{}
	for key, value := range opts.Params {
		query.Set(key, value)
	}
	// Gophercloud2.15's automatic V2 signer uses '+' for query spaces. Supply
	// the native percent-encoded signature so HTTP-date spaces reach TTL parsing.
	canonical := strings.ReplaceAll(query.Encode(), "+", "%20")
	signed := strings.Join([]string{opts.Verb, opts.Host, opts.Path, canonical}, "\n")
	mac := hmac.New(sha256.New, []byte(credential.Secret))
	_, _ = mac.Write([]byte(signed))
	opts.Signature = mac.Sum(nil)
	return opts
}

func TestGophercloudSignedTimestampAcceptsNativeHTTPDates(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	now := time.Now().UTC()
	timestamp := now.Format("Mon Jan _2 15:04:05 2006")
	for _, exchange := range []struct {
		name    string
		result  tokens.CreateResult
		subject bool
	}{
		{"EC2 ctime", ec2tokens.Create(t.Context(), f.admin, httpDateEC2Options(f.credential, timestamp)), true},
		{"S3 ctime", ec2tokens.ValidateS3Token(t.Context(), f.admin,
			s3LegacyOptions(f.credential, "GET\n\n\n"+timestamp+"\n/bucket")), false},
	} {
		t.Run(exchange.name, func(t *testing.T) {
			require.NoError(t, exchange.result.Err)
			id, err := exchange.result.ExtractTokenID()
			require.NoError(t, err)
			if exchange.subject {
				assert.NotEmpty(t, id)
			} else {
				assert.Empty(t, id)
				assert.Empty(t, exchange.result.Header.Values("X-Subject-Token"))
			}
			user, err := exchange.result.ExtractUser()
			require.NoError(t, err)
			assert.Equal(t, f.credential.UserID, user.ID)
			project, err := exchange.result.ExtractProject()
			require.NoError(t, err)
			assert.Equal(t, f.credential.TenantID, project.ID)
		})
	}
}

func TestGophercloudSignedHTTPDateZonesAndFractionRejection(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	now := time.Now().UTC()
	for _, test := range []struct {
		name, timestamp string
		accepted        bool
	}{
		{"PST fixed offset", now.Add(-8*time.Hour).Format("Mon, 02 Jan 2006 15:04:05") + " PST", true},
		{"GMT", now.Format(http.TimeFormat), true},
		{"numeric UTC", now.Format(time.RFC1123Z), true},
		{"fractional RFC clock", now.Format("Mon, 02 Jan 2006 15:04:05") + ".5 GMT", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, exchange := range []struct {
				name    string
				result  tokens.CreateResult
				subject bool
			}{
				{"EC2", ec2tokens.Create(t.Context(), f.admin, httpDateEC2Options(f.credential, test.timestamp)), true},
				{"S3", ec2tokens.ValidateS3Token(t.Context(), f.admin,
					s3LegacyOptions(f.credential, "GET\n\n\n"+test.timestamp+"\n/bucket")), false},
			} {
				t.Run(exchange.name, func(t *testing.T) {
					if !test.accepted {
						require.Error(t, exchange.result.Err)
						assert.True(t, gophercloud.ResponseCodeIs(exchange.result.Err, http.StatusUnauthorized),
							"%v", exchange.result.Err)
						assert.Empty(t, exchange.result.Header.Values("X-Subject-Token"))
						return
					}
					require.NoError(t, exchange.result.Err)
					id, err := exchange.result.ExtractTokenID()
					require.NoError(t, err)
					if exchange.subject {
						assert.NotEmpty(t, id)
					} else {
						assert.Empty(t, id)
						assert.Empty(t, exchange.result.Header.Values("X-Subject-Token"))
					}
					user, err := exchange.result.ExtractUser()
					require.NoError(t, err)
					assert.Equal(t, f.credential.UserID, user.ID)
					project, err := exchange.result.ExtractProject()
					require.NoError(t, err)
					assert.Equal(t, f.credential.TenantID, project.ID)
				})
			}
		})
	}
}
