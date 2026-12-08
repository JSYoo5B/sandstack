package identity

import (
	"encoding/json"
	"testing"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These cases follow the pinned Werkzeug Request.args and URL-quote codec,
// including the distinction between literal and percent-encoded invalid UTF-8.
func TestRevocationSinceQueryPreservesWerkzeugValues(t *testing.T) {
	for _, test := range []struct{ name, raw, want string }{
		{"absent", "marker=ignored", ""},
		{"first empty", "since=&since=invalid", ""},
		{"first value", "since=first&since=second", "first"},
		{"encoded key and plus", "s%69nce=2020-01-01T00%3A00%3A00%2B01%3A00", "2020-01-01T00:00:00+01:00"},
		{"form plus", "since=a+b", "a b"},
		{"malformed percent", "since=%zz", "%zz"},
		{"encoded invalid UTF-8", "since=%ff%ab", "%FF%AB"},
		{"partial UTF-8", "since=%E2%28%A1", "%E2(%A1"},
		{"single decode", "since=%25ff", "%ff"},
		{"unrelated malformed escape", "ignored=%zz&since=selected", "selected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := revocationSinceQuery(test.raw)

			require.NoError(t, err)
			assert.Equal(t, test.want, value)
		})
	}
	_, err := revocationSinceQuery("ignored=" + string([]byte{0xff}) + "&since=")
	assert.ErrorIs(t, err, appidentity.ErrUnexpected)
}

// Keystone RevokeEvent.to_dict uses prefixed selector names and common.utils
// isotime, which floors microseconds even for the subsecond timestamp shape.
func TestRevocationEventWireProjection(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 987654000, time.FixedZone("offset", 3600))
	userID, trustID, consumerID := "user", "", "consumer"
	body := describeRevocationEvent(domainidentity.RevocationEvent{
		UserID: &userID, TrustID: &trustID, ConsumerID: &consumerID,
		IssuedBefore: at, RevokedAt: at, ExpiresAt: &at,
	})

	encoded, err := json.Marshal(body)

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"user_id":"user", "OS-TRUST:trust_id":"", "OS-OAUTH1:consumer_id":"consumer",
		"issued_before":"2026-01-02T02:04:05.000000Z",
		"revoked_at":"2026-01-02T02:04:05.000000Z",
		"expires_at":"2026-01-02T02:04:05Z"
	}`, string(encoded))
}
