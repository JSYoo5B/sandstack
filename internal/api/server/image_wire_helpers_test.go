package server_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const glancePlainErrorType = "text/plain; charset=UTF-8"

func glanceErrorMessage(t *testing.T, body []byte) string {
	t.Helper()
	status, rest, found := strings.Cut(string(body), "\n\n")
	require.True(t, found, "%q", body)
	require.Regexp(t, `^\d{3} [A-Za-z -]+$`, status)
	message, found := strings.CutSuffix(rest, "\n\n   ")
	require.True(t, found, "%q", body)
	return message
}

func glanceUnsupportedMediaDetail(t *testing.T, mediaType string, body []byte) string {
	t.Helper()
	prefix := "415 Unsupported Media Type\n\nThe request media type " + mediaType +
		" is not supported by this server. \n\n "
	detail, found := strings.CutPrefix(string(body), prefix)
	require.True(t, found, "%q", body)
	return detail
}

func waitForImageSecond(t *testing.T) {
	t.Helper()
	timer := time.NewTimer(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
		t.Fatal("test cancelled before the next second")
	}
}

func glanceLinkQuery(values url.Values) url.Values {
	last := url.Values{}
	for key, entries := range values {
		last.Set(key, entries[len(entries)-1])
	}
	return last
}
